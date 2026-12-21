package highlight

import (
	"github.com/ekesti/limn"
	"github.com/ekesti/limn/theme"
)

// Light is the LEWTEC Light palette. It draws LEWTEC navy #0d3559 text on
// white. Copy the value before changing a field.
var Light = theme.Theme{
	Name:    "lewtec-light",
	Scheme:  theme.SchemeLight,
	Bg:      "#ffffff",
	Fg:      "#0d3559",
	Numbers: "#5f7183",
	Tokens: theme.Palette{
		limn.Keyword:     "#0b5a9e",
		limn.Type:        "#0a6b58",
		limn.Constant:    "#8a5200",
		limn.Number:      "#8a5200",
		limn.String:      "#1e6b34",
		limn.Escape:      "#8a5200",
		limn.Comment:     "#5f7183",
		limn.Func:        "#5b3a91",
		limn.Variable:    "#a62f3f",
		limn.Property:    "#7a4a00",
		limn.Operator:    "#0d3559",
		limn.Punctuation: "#5f7183",
		limn.Section:     "#0b5a9e",
		limn.Inserted:    "#1e6b34",
		limn.Deleted:     "#a62f3f",
		limn.Error:       "#b3261e",
	},
}

// Dark is the LEWTEC Dark palette. It draws light text on LEWTEC navy
// #0d3559. It is the default for New. Copy the value before changing a field.
var Dark = theme.Theme{
	Name:    "lewtec-dark",
	Scheme:  theme.SchemeDark,
	Bg:      "#0d3559",
	Fg:      "#e4edf7",
	Numbers: "#9fb4c9",
	Tokens: theme.Palette{
		limn.Keyword:     "#8ecbff",
		limn.Type:        "#79dfc0",
		limn.Constant:    "#ffd08a",
		limn.Number:      "#ffd08a",
		limn.String:      "#a8e7a1",
		limn.Escape:      "#ffd08a",
		limn.Comment:     "#9fb4c9",
		limn.Func:        "#d4b8ff",
		limn.Variable:    "#ffb3b3",
		limn.Property:    "#ffd9a3",
		limn.Operator:    "#b8d4ef",
		limn.Punctuation: "#9fb4c9",
		limn.Section:     "#8ecbff",
		limn.Inserted:    "#a8e7a1",
		limn.Deleted:     "#ffb3b3",
		limn.Error:       "#ff8f8f",
	},
}
