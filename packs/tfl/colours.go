package tfl

import "slices"

// A Line is a TfL line as the pack draws it: its id, its name, the short
// name a shared row uses, and its colour (phase 2's R9.6, design D29).
// Colours only name lines (R14.1): the pack draws no roundel and no TfL
// typeface.
type Line struct {
	ID, Name, Short, Colour string
}

// lineList is the tube lines, the Elizabeth line and the DLR, in design
// §Line colours' order.
//
// Source: design §Line colours, the widely published values of TfL's colour
// standard for print, as the approved mockup used them; the Elizabeth line's
// is in TfL's own Elizabeth line design idiom. The design's table is the one
// place to change them, and testdata/line-colours.tsv is its copy
// (TestLineColoursTable). The short names are the approved mockup's
// (mockup/assets/bar.js).
var lineList = []Line{
	{"bakerloo", "Bakerloo", "Bak", "#B36305"},
	{"central", "Central", "Cen", "#E32017"},
	{"circle", "Circle", "Cir", "#FFD300"},
	{"district", "District", "Dis", "#00782A"},
	{"hammersmith-city", "Hammersmith & City", "H&C", "#F3A9BB"},
	{"jubilee", "Jubilee", "Jub", "#A0A5A9"},
	{"metropolitan", "Metropolitan", "Met", "#9B0056"},
	{"northern", "Northern", "Nor", "#000000"},
	{"piccadilly", "Piccadilly", "Pic", "#003688"},
	{"victoria", "Victoria", "Vic", "#0098D4"},
	{"waterloo-city", "Waterloo & City", "W&C", "#95CDBA"},
	{"elizabeth", "Elizabeth line", "Eliz", "#6950A1"},
	{"dlr", "DLR", "DLR", "#00A4A7"},
}

// BusColour is a bus route's badge colour: TfL's bus red, from the same
// table.
const BusColour = "#DC241F"

// Lines are the pack's lines, in design §Line colours' order: for the setup
// page's tube lines (phase 2's R12.4), as for the pack's own cards.
func Lines() []Line { return slices.Clone(lineList) }

// lineTable is lineList by id: how the pack's cards draw each line.
var lineTable = func() map[string]Line {
	m := make(map[string]Line, len(lineList))
	for _, l := range lineList {
		m[l.ID] = l
	}
	return m
}()
