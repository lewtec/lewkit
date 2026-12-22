package vm

// Network is the guest's network.
type Network struct {
	// Publish are host ports forwarded to guest ports.
	Publish []Port
}

// Port is one published port.
type Port struct {
	// Protocol is the transport protocol.
	Protocol Protocol
	// HostAddress is the host's listen address, such as ":8080" or
	// "127.0.0.1:8080".
	HostAddress string
	// GuestPort is the guest port that receives the traffic.
	GuestPort uint16
}

// Protocol is a transport protocol.
//
//lewkit:enum
type Protocol string

// The protocols.
const (
	ProtocolTCP Protocol = "tcp"
	ProtocolUDP Protocol = "udp"
)
