package siteplan

import "github.com/WhiteRoomLab/whiteroom/internal/content"

// Stage is one of the stages 6 to 8 of the build (4.3), which Site.RunStages runs in order.
type Stage int

const (
	StageAcross  Stage = iota + 6 // the checks across entities (CheckAcross)
	StagePlan                     // the plan of the pages and the other outputs (Plan)
	StageOutputs                  // the redirects and the duplicates of the output paths (ResolveRedirects, CheckOutputs)
)

// Stages are what Site.RunStages needs besides the site.
type Stages struct {
	Problems  func(Stage) Report              // the Report of the problems of a stage; called once, before the stage
	Warnings  Report                          // the warnings of the redirects
	MediaPath func(id string) (string, error) // the path of the file of a medium; nil: content.MediaDir, without the originals
	Done      func(Stage, *Plan) bool         // after each stage, with the plan from StagePlan on; false stops
}

// RunStages runs stages 6 to 8 of the build on s in order, which the build and the save operations share, and returns
// the redirects that the servers serve, or nil if Done stopped it before StageOutputs. It never stops by itself:
// whether the problems of a stage stop it is up to Done.
func (s *Site) RunStages(st Stages) []Redirect {
	s.CheckAcross(st.Problems(StageAcross))
	if !st.Done(StageAcross, nil) {
		return nil
	}
	plan := s.Plan(st.Problems(StagePlan))
	if !st.Done(StagePlan, plan) {
		return nil
	}
	mediaPath := st.MediaPath
	if mediaPath == nil {
		mediaPath = func(id string) (string, error) { return content.MediaDir(id), nil }
	}
	report := st.Problems(StageOutputs)
	redirects := s.ResolveRedirects(plan, mediaPath, st.Warnings, report)
	CheckOutputs(plan.Outputs, redirects, report)
	st.Done(StageOutputs, plan)
	return redirects
}
