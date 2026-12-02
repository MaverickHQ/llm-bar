// Package tfl is the Transport for London pack: bus arrivals, disruptions
// and line status (design §Architecture, R3).
package tfl

import "github.com/MaverickHQ/llm-bar/kit"

// Register adds the pack's sources, processors, templates, tools and credit
// to r (R10.4). The tools registered in r reach the API that the runtime
// gives the sources made from r (settings).
func Register(r *kit.Registry) {
	s := &settings{base: DefaultBaseURL}
	r.AddSource("tfl.arrivals", kit.SourceDef{
		Kind: kit.KindPoll, Ceiling: kit.Interrupt, Sensitivity: kit.Public, LLM: kit.LLMAllow, Poll: s.track(newArrivals),
	})
	r.AddSource("tfl.disruptions", kit.SourceDef{
		Kind: kit.KindPoll, Ceiling: kit.Interrupt, Sensitivity: kit.Public, LLM: kit.LLMAllow, Poll: s.track(newDisruptions),
	})
	r.AddSource("tfl.status", kit.SourceDef{
		Kind: kit.KindPoll, Ceiling: kit.Show, Sensitivity: kit.Public, LLM: kit.LLMAllow, Poll: s.track(newStatus),
	})
	// follow's, which leave_by reads (ADR 0020's decision 5), and the vehicles
	// source, which fetches the followed vehicles' arrivals (ADR 0021's
	// decision 10). Its signals are only for follow's card, so none of it
	// goes to the LLM.
	fs := newFollowState()
	r.AddSource("tfl.vehicles", kit.SourceDef{
		Kind: kit.KindPoll, Ceiling: kit.Show, Sensitivity: kit.Public, LLM: kit.LLMDeny, Poll: s.track(newVehicles(fs)),
	})
	r.AddProcessor("tfl.leave_by", newLeaveBy(fs))
	r.AddProcessor("tfl.ghost", newGhost)
	r.AddProcessor("tfl.affects", newAffects)
	r.AddProcessor("tfl.follow", newFollow(fs))
	r.AddProcessor("tfl.tube", newTube)
	r.AddTemplate("tfl.board", board{})
	r.AddTemplate("tfl.follow", followLine{})
	r.AddTemplate("tfl.disruption", disruptionNotice{})
	r.AddTemplate("tfl.status", statusLine{})
	r.AddTemplate("tfl.brief", briefSummary{})
	r.AddTemplate("tfl.tube", tubeRow{})
	r.AddTemplate("tfl.tube_line", tubeLine{})
	for _, t := range s.tools() {
		r.AddTool("tfl."+t.name, t)
	}
	// TfL's licence requires this wherever its data is shown, and forbids
	// implying endorsement (D13, R9.10).
	r.AddCredit("tfl", "Powered by TfL Open Data")
}
