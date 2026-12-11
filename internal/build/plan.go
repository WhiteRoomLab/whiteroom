package build

import (
	"github.com/WhiteRoomLab/whiteroom/internal/siteplan"
)

// setPlan keeps the plan of the pages and the other outputs (siteplan.Site.Plan) as the build's own, and finds the
// translations of the entries and the terms (groupTranslations).
func (b *builder) setPlan(pl *siteplan.Plan) {
	b.base, b.loc = pl.Base, pl.Location
	b.entryPaths, b.termPaths, b.authorPaths = pl.EntryPaths, pl.TermPaths, pl.AuthorPaths
	b.outputs = pl.Outputs
	b.pages = pl.Pages
	b.groupTranslations()
}
