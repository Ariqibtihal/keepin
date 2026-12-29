package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/update"
)

// On Linux Keepin belongs to the package manager, or to the script that
// installed it: a new version is told of, and its page opened, but nothing of
// it is downloaded (Deps.Linux).

// releasesPage has every release, for one whose manifest names no page.
const releasesPage = "https://github.com/fraxzu/keepin/releases"

// offerTitle is the title of the update banner, and what is announced of it.
func (m *Model) offerTitle(l i18n.Lang, a *update.Artifact) string {
	if a != nil && m.d.Linux {
		return i18n.F(l, "update.told.title", a.Version)
	}
	return updTitle(l, a)
}

// toldBanner is updateBanner on Linux.
func toldBanner(m *Model, fits, compact func() bool) {
	ui.Show(func() bool { return m.updOffer() != nil && fits() }, func() {
		m.updBanner = notice(func() string { return m.offerTitle(m.lang.Get(), m.updOffer()) }, func() string {
			l := m.lang.Get()
			if failed := m.updErr.Get(); failed != "" {
				return i18n.T(l, failed)
			}
			return i18n.T(l, "update.told.how")
		}, func() {
			releaseButton(m)
			button("ghost", nil, m.t("update.banner.close"), m.dismissUpdate).Style(smallPill).Label(m.t("update.banner.close.label"))
		})
		m.updBanner.Style(s.When(compact, s.Of(s.PaddingX(12), s.PaddingY(10), s.Gap(8))))
	})
}

// releaseButton opens the page of the release found, where its packages are.
func releaseButton(m *Model) {
	ui.Show(func() bool { return m.d.Linux && m.d.OpenURL != nil && m.upd.Get().Available != nil }, func() {
		button("primary", nil, m.t("update.told.page"), func() {
			page := releasesPage
			if a := m.upd.Peek().Available; a != nil && a.Notes != "" {
				page = a.Notes
			}
			m.openNotes(page)
		}).Style(smallPill)
	})
}
