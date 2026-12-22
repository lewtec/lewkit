# Live migration of lewkit virtual machines

This note is the feasibility analysis for moving a running guest
between hosts. It covers what x/vm exposes, what the Roomette backend
can do today, and what a live-migration design would need.

## What live migration means

Live migration moves a running guest to another host with bounded
downtime. It needs four things:

1. A way to capture CPU, memory, and device state while the guest is
   paused, or to copy memory while it runs and stop only for the final
   delta.
2. A transport for that state and a restore path on the target.
3. A consistency point for disks, so the file system is clean when the
   guest resumes elsewhere.
4. A plan for network connections, which cannot move with the guest
   unless the network stack's state moves too.

The two common families are pre-copy (iteratively copy dirty memory,
then stop-and-copy the remainder) and post-copy (start the target,
fetch pages on demand). A third is checkpoint/restore of the whole
process, for example with CRIU.

## What the stack has today

The x/vm model is a Config and a Machine:

    type Machine interface {
        Wait(ctx context.Context) error
        Stop(ctx context.Context) error
        Stats(ctx context.Context) (Stats, error)
    }

It has no snapshot, checkpoint, or restore operation. The Roomette
backend maps Config to roomette.Config and runs roomette.Run in a
goroutine. Its machine holds a cancel function, a done channel, the
memory monitor, the network, and the host files and shares.

Roomette is a pure-Go VMM. Its kernel is upstream Linux built for
WebAssembly, its guest CPUs are translated to host code, guest memory is
the WebAssembly memory, and its devices (block, network, virtiofs, vsock,
console) are Go structures in the same process.

The kernel port does not carry Linux's snapshot or hibernation support.
The notes under tools/kernel in the Roomette tree document the port and
the patches it keeps, and snapshot code is not among them. There is no
guest ABI for freezing the kernel's state.

## What can move today

Cold migration already works, because everything durable is a host
file:

- An image rootfs is immutable and can be shared or copied.
- A container's state directory (the exit code, the entry and exec
  scripts, the console log) is under the app data directory. Its
  writable root layer is a guest tmpfs, so it is lost on stop, as with
  docker rm.
- Volumes are host directories.

A cold migration is: stop the container, copy the state directory and
any changed volumes to the target, and start it again with the same
image. Downtime is a stop, a copy, and a boot. For a container whose
entrypoint is restartable, that is enough for host evacuation and
upgrades.

## What live migration is missing

| State | Where it lives | Movable today |
| --- | --- | --- |
| Guest RAM | Roomette's WebAssembly memory | No export |
| vCPU registers and translation cache | Go structures in Roomette | No export |
| Virtio queues | Device structures | No export |
| Block writes in flight | Overlay delta and disk files | Files are on the host, but there is no guest freeze |
| virtiofs handles | Host directory handles | Remountable; cached attributes are lost |
| Network connections | gVisor netstack, published listeners | TCP state is not exposed; connections break |
| vsock and console | Pipes and listeners | Not transferable |
| Guest clock | Roomette's clock | Reset on the target |

The largest gaps are memory and CPU state. Neither is exposed by the
Roomette API, and the kernel has no snapshot ABI to make a paused guest
consistent.

## A possible path

1. Upstream in Roomette: a pause operation that stops the vCPUs, plus
   export and import of guest memory, vCPU registers, and device state.
   This is the hard part and is not something x/vm can fake.
2. In x/vm: an optional interface next to Machine, so backends without
   snapshots stay simple:

       type Snapshotter interface {
           Snapshot(ctx context.Context) (Snapshot, error)
           Restore(ctx context.Context, snapshot Snapshot) (Machine, error)
       }

3. Pre-copy loop: take a memory snapshot, track dirty pages (which
   needs write protection or shadow tracking of the WebAssembly memory),
   send it, repeat until the remaining delta is small, then stop the
   guest, send the last delta and device state, and resume on the target.
4. Network: either keep addresses and accept that TCP connections
   break, or expose the netstack's connection state. The first is what a
   container restart does; the second is a much larger project.
5. Disk: the image share is read-only, and the writable layer is a
   guest tmpfs that a restart discards. Freezing the guest file system
   (fsfreeze) or quiescing the application would only matter if the
   writable layer were made durable first.
6. Console and exec: the old daemon closes, and the target starts a new
   console shell. The exec channel is stateless, so nothing needs to
   migrate but the log.

## Alternatives

- Application checkpointing inside the guest (CRIU or a database's own
  checkpoint) depends on kernel features the Roomette kernel may not
  have, and was not tested.
- Cold restart from the same rootfs and state is available now and is
  the recommended answer until Roomette can export a paused guest.
- Replicated stateless services avoid migration entirely.

## Recommendation

Do not add migration to x/vm yet. There is nothing to implement against
until the backend can export a paused guest, and a half-built Snapshotter
would be scaffolding. The useful next step is cold migration in the
container store (export and import of a container's state directory),
which is testable today. Revisit live migration when Roomette exposes
memory and device state, and add the optional interface then.

## What a future test must prove

- A process in the guest continues after the move with the same pid,
  memory contents, and file descriptors.
- An open TCP connection either survives or is documented to break.
- A disk write that the guest flushed before the pause is on the target.
- The console and exec channel work from the target's daemon.
