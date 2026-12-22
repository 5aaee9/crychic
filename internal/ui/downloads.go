// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

type downloadStatus uint8

const (
	downloadActive downloadStatus = iota
	downloadDone
	downloadFailed
)

// downloadItem is one row of the transfers list: a download, an image pack
// export, or a composer upload when UploadID is set.
type downloadItem struct {
	AccountID     string
	MXC           id.ContentURIString
	ExportKey     string
	UploadID      int
	Filename      string
	MIME          string
	Path          string
	RoomID        id.RoomID
	RoomName      string
	RoomAbbr      string
	RoomAvatarMXC id.ContentURIString
	RoomColorIdx  int
	// Downloaded is the bytes moved so far, sent for an upload.
	Downloaded int64
	Total      int64
	Status     downloadStatus
	Error      string
	// UploadErr is why an upload failed.
	UploadErr error
	// Openable is safeToOpen of the saved file.
	Openable bool
}

func (d downloadItem) key() string {
	if d.UploadID != 0 {
		return uploadTransferKey(d.UploadID)
	}
	if d.ExportKey != "" {
		return d.ExportKey
	}
	return string(d.MXC)
}

func (d downloadItem) progressPct() float32 {
	if d.Total <= 0 {
		return 0
	}
	pct := float32(d.Downloaded) * 100 / float32(d.Total)
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func (a *App) bumpDownloads() {
	if a.dlRev != nil {
		a.dlRev.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func uploadTransferKey(uploadID int) string {
	return "upload:" + strconv.Itoa(uploadID)
}

func (a *App) downloadForMXC(mxc id.ContentURIString) (downloadItem, bool) {
	if mxc == "" {
		return downloadItem{}, false
	}
	if a.dlRev != nil {
		_ = a.dlRev.Get()
	}
	a.dlMu.RLock()
	defer a.dlMu.RUnlock()
	for _, it := range a.downloads {
		if it.UploadID == 0 && it.MXC == mxc {
			return it, true
		}
	}
	return downloadItem{}, false
}

func (a *App) activeDownloadSummary() (active int, pct float32, indeterminate bool) {
	if a.dlRev != nil {
		_ = a.dlRev.Get()
	}
	a.dlMu.RLock()
	defer a.dlMu.RUnlock()
	var sumDown, sumTotal int64
	allKnown := true
	for _, it := range a.downloads {
		if it.Status == downloadActive {
			active++
			sumDown += it.Downloaded
			if it.Total > 0 && it.ExportKey == "" {
				sumTotal += it.Total
			} else {
				allKnown = false
			}
		}
	}
	if active == 0 {
		return 0, 0, false
	}
	if !allKnown || sumTotal <= 0 {
		return active, 0, true
	}
	p := float32(sumDown) * 100 / float32(sumTotal)
	if p > 100 {
		p = 100
	}
	return active, p, false
}

func (a *App) listDownloads() []downloadItem {
	if a.dlRev != nil {
		_ = a.dlRev.Get()
	}
	a.dlMu.RLock()
	out := make([]downloadItem, len(a.downloads))
	copy(out, a.downloads)
	a.dlMu.RUnlock()
	return out
}

func (a *App) upsertDownload(it downloadItem) {
	a.dlMu.Lock()
	found := false
	for i := range a.downloads {
		if a.downloads[i].key() == it.key() {
			a.downloads[i] = it
			found = true
			break
		}
	}
	if !found {
		// Prepend newest download to top of list.
		a.downloads = append([]downloadItem{it}, a.downloads...)
	}
	a.dlMu.Unlock()
	a.bumpDownloads()
}

func (a *App) removeDownload(key string) {
	a.dlMu.Lock()
	for i := range a.downloads {
		if a.downloads[i].key() == key {
			a.downloads = append(a.downloads[:i], a.downloads[i+1:]...)
			break
		}
	}
	a.dlMu.Unlock()
	a.bumpDownloads()
}

func (a *App) clearFinishedDownloads() {
	a.dlMu.Lock()
	kept := a.downloads[:0]
	for _, it := range a.downloads {
		if it.Status == downloadActive {
			kept = append(kept, it)
		}
	}
	a.downloads = kept
	a.dlMu.Unlock()
	a.bumpDownloads()
}

// Leave the type to the system rather than trust the sender's MIME type.
func (a *App) openDownload(cx *core.Scope, it downloadItem) {
	if it.Status != downloadDone || it.Path == "" || !it.Openable {
		return
	}
	// Save As may have replaced the file since the download finished.
	go func() {
		openable := safeToOpen(it.Path)
		cx.Post(func() {
			if !openable {
				if isMobilePlatform(cx) {
					a.shareDownload(cx, it)
				} else {
					a.revealSavedFile(cx, it.Path)
				}
				return
			}
			cx.OpenFile(core.SharedFile{Path: it.Path}, func(opened bool, err error) {
				if err != nil {
					a.showErrorToast(err, locales.DlOpenFailed(cx, formatMatrixError(locales.For(cx), err)))
				} else if !opened {
					a.showToast(locales.DlNoAppAvailable(cx))
				}
			})
		})
	}()
}

func (a *App) revealSavedFile(cx *core.Scope, path string) {
	if isMobilePlatform(cx) {
		a.shareFile(cx, path, filepath.Base(path), "")
		return
	}
	desktop.RevealFile(cx, path, func(err error) {
		if err != nil {
			a.showErrorToast(err, locales.DlOpenFailed(cx, formatMatrixError(locales.For(cx), err)))
		}
	})
}

func (a *App) shareFile(cx *core.Scope, path, name, mimeType string) {
	if path == "" {
		return
	}
	name = cmp.Or(name, filepath.Base(path))
	mimeType = cmp.Or(mimeType, inferFileMIME(name, path, "", nil))
	cx.Share(core.ShareOptions{Files: []core.SharedFile{{
		Path: path,
		Name: name,
		MIME: mimeType,
	}}}, func(shown bool, err error) {
		switch {
		case err != nil:
			a.showErrorToast(err, locales.DlShareFailed(cx, formatMatrixError(locales.For(cx), err)))
		case !shown:
			a.showToast(locales.DlShareUnavailable(cx))
		}
	})
}

func (a *App) shareDownload(cx *core.Scope, it downloadItem) {
	a.shareFile(cx, it.Path, it.Filename, it.MIME)
}

// activateSavedDownload opens or shares a finished download on mobile, and
// reveals it in the file manager on desktop.
func (a *App) activateSavedDownload(cx *core.Scope, it downloadItem) {
	if isMobilePlatform(cx) {
		if it.Openable {
			a.openDownload(cx, it)
		} else {
			a.shareDownload(cx, it)
		}
		return
	}
	a.revealSavedFile(cx, it.Path)
}

func (a *App) savedDownloadIcon(cx *core.Scope, it downloadItem) *core.SVG {
	if isMobilePlatform(cx) {
		if it.Openable {
			return lucide.ExternalLink()
		}
		return lucide.Share2()
	}
	return lucide.FolderOpen()
}

func (a *App) savedDownloadLabel(cx *core.Scope, it downloadItem) string {
	if isMobilePlatform(cx) {
		if it.Openable {
			return locales.AttachOpenInAppLower(cx)
		}
		return locales.DlShare(cx)
	}
	return locales.DlShowInFolderLower(cx)
}

func (a *App) savedDownloadMenuLabel(cx *core.Scope, it downloadItem) string {
	if isMobilePlatform(cx) {
		if it.Openable {
			return locales.AttachOpenInApp(cx)
		}
		return locales.DlShare(cx)
	}
	return locales.DlShowInFolder(cx)
}

// savedAttachment is the finished download of m.
func (a *App) savedAttachment(m *state.Message) (downloadItem, bool) {
	if m == nil || m.MediaMXC == "" {
		return downloadItem{}, false
	}
	dl, ok := a.downloadForMXC(m.MediaMXC)
	return dl, ok && dl.Status == downloadDone && dl.Path != ""
}

// openAttachment hands a saved attachment to another app. It never
// downloads, so opening is always a separate choice from saving.
func (a *App) openAttachment(cx *core.Scope, m *state.Message) {
	if dl, ok := a.savedAttachment(m); ok {
		a.openDownload(cx, dl)
	}
}

// downloadOrRevealAttachment saves m into Downloads, or shows the saved copy
// in the file manager.
func (a *App) downloadOrRevealAttachment(cx *core.Scope, m *state.Message) {
	a.downloadAttachment(cx, m, a.activateSavedDownload, nil)
}

// saveAttachmentAs asks where to save m, then downloads it there with its
// progress in Transfers. Mobile platforms cannot name a destination before
// downloading, so the file downloads into the app's storage and the system
// save dialog copies it to where the user chooses.
func (a *App) saveAttachmentAs(cx *core.Scope, m *state.Message) {
	if m == nil || m.MediaMXC == "" || a.matrix == nil {
		return
	}
	if dl, ok := a.downloadForMXC(m.MediaMXC); ok && dl.Status == downloadActive {
		return
	}
	name := media.SanitizeFilename(attachmentTitle(locales.For(cx), m))
	if isMobilePlatform(cx) {
		a.downloadAttachmentForSave(cx, m, func(cx *core.Scope, dl downloadItem) {
			a.saveDownload(cx, dl, name, false)
		})
		return
	}
	cx.ChooseSaveDestination(core.SaveOptions{Name: name, Start: a.downloadsDir()}, func(path string, err error) {
		if err != nil {
			a.showErrorToast(err, locales.DlFailedDetail(cx, formatMatrixError(locales.For(cx), err)))
			return
		}
		if path == "" {
			return
		}
		mxc, encFile, expected := m.MediaMXC, m.MediaFile, m.MediaSize
		item := a.makeDownloadItem(m.RoomID, filepath.Base(path), m.MediaMime)
		item.MXC = mxc
		item.Total = expected
		media := a.matrix.Media()
		a.runDownload(item, func(_ string, progress func(int64, int64)) (string, error) {
			return media.SaveAttachmentAs(context.Background(), mxc, encFile, path, expected, progress)
		})
	})
}

// downloadAttachmentForSave downloads m into the app's storage when needed,
// then calls export on the engine goroutine with the finished download.
func (a *App) downloadAttachmentForSave(cx *core.Scope, m *state.Message, export func(*core.Scope, downloadItem)) {
	a.downloadAttachment(cx, m, export, export)
}

func (a *App) downloadAttachment(cx *core.Scope, m *state.Message, onExisting, onDownloaded func(*core.Scope, downloadItem)) {
	if m == nil || m.MediaMXC == "" || a.matrix == nil {
		return
	}
	mxc := m.MediaMXC
	if dl, ok := a.downloadForMXC(mxc); ok {
		if dl.Status == downloadActive {
			return
		}
		if dl.Status == downloadDone && dl.Path != "" {
			if _, err := os.Stat(dl.Path); err == nil {
				if onExisting != nil {
					onExisting(cx, dl)
				}
				return
			}
			a.removeDownload(string(mxc))
		}
	}
	name := attachmentTitle(locales.For(cx), m)
	encFile := m.MediaFile
	expected := m.MediaSize
	item := a.makeDownloadItem(m.RoomID, name, m.MediaMime)
	item.MXC = mxc
	item.Total = expected
	media := a.matrix.Media()
	a.runDownloadThen(item, func(dir string, progress func(int64, int64)) (string, error) {
		return media.DownloadAttachment(context.Background(), mxc, encFile, name, dir, expected, progress)
	}, onDownloaded)
}

// exportDownload saves a finished download to the system photo library for
// images and through the system save dialog for other files.
func (a *App) exportDownload(cx *core.Scope, dl downloadItem, name string) {
	a.saveDownload(cx, dl, name, true)
}

func (a *App) saveDownload(cx *core.Scope, it downloadItem, name string, preferPhoto bool) {
	if it.Path == "" {
		return
	}
	name = cmp.Or(name, it.Filename, filepath.Base(it.Path))
	mimeType := cmp.Or(it.MIME, inferFileMIME(name, it.Path, "", nil))
	onResult := func(saved bool, path string, err error) {
		a.showSaveResult(cx, saved, path, name, err)
	}
	if preferPhoto {
		if photoMIME, ok := photoSaveMIME(mimeType, name); ok {
			cx.SavePhoto(core.PhotoSaveOptions{Name: name, MIME: photoMIME, Path: it.Path}, onResult)
			return
		}
	}
	cx.SaveFile(core.SaveOptions{Path: it.Path, Name: name, MIME: mimeType}, onResult)
}

func (a *App) saveDownloadAs(cx *core.Scope, it downloadItem) {
	a.saveDownload(cx, it, it.Filename, false)
}

func (a *App) shareAttachment(cx *core.Scope, m *state.Message) {
	a.downloadAttachmentForSave(cx, m, a.shareDownload)
}

func (a *App) attachmentMenuActions(msgAt func() *state.Message) (download, saveAs, open, share messageMenuAction) {
	available := func() bool { m := msgAt(); return m != nil && !m.IsRedacted && m.MediaMXC != "" }
	downloading := func() bool {
		m := msgAt()
		if m == nil {
			return false
		}
		dl, ok := a.downloadForMXC(m.MediaMXC)
		return ok && dl.Status == downloadActive
	}
	saved := func() (downloadItem, bool) { return a.savedAttachment(msgAt()) }
	download = messageMenuAction{
		ID: "download", When: available,
		Icon: func() *core.SVG {
			if dl, ok := saved(); ok {
				return a.savedDownloadIcon(a.chatRootScope(), dl)
			}
			return lucide.Download()
		},
		Label: func(cx *core.Scope) string {
			if dl, ok := saved(); ok {
				return a.savedDownloadMenuLabel(cx, dl)
			}
			return locales.AttachDownload(cx)
		},
		OnSelect: func(cx *core.Scope) { a.downloadOrRevealAttachment(cx, msgAt()) },
	}
	saveAs = messageMenuAction{
		ID: "save-as", Icon: lucide.Save, Label: locales.AttachSaveAs, When: available,
		OnSelect: func(cx *core.Scope) { a.saveAttachmentAs(cx, msgAt()) },
	}
	// On mobile, the primary saved-download action already opens openable files
	// and shares non-openable ones, so hide the secondary action that would
	// duplicate it.
	open = messageMenuAction{
		ID: "open-in-app", Icon: lucide.ExternalLink, Label: locales.AttachOpenInApp,
		When:     func() bool { dl, ok := saved(); return ok && dl.Openable && !a.mobilePlatform() },
		OnSelect: func(cx *core.Scope) { a.openAttachment(cx, msgAt()) },
	}
	share = messageMenuAction{
		ID: "share", Icon: lucide.Share2, Label: locales.DlShare,
		When: func() bool {
			if dl, ok := saved(); ok && !dl.Openable {
				return false
			}
			return available() && !downloading() && a.mobilePlatform()
		},
		OnSelect: func(cx *core.Scope) { a.shareAttachment(cx, msgAt()) },
	}
	return download, saveAs, open, share
}

func (a *App) attachmentMenuItems(cx *core.Scope, msgAt func() *state.Message) core.Node {
	download, saveAs, open, share := a.attachmentMenuActions(msgAt)
	item := func(cx *core.Scope, action messageMenuAction) core.Node {
		return a.adwContextMenuItemFunc(action.Icon, func() string { return action.Label(cx) }, func() { action.OnSelect(cx) })
	}
	return core.Show{
		When: func() bool { _, ok := a.savedAttachment(msgAt()); return ok },
		Then: func(cx *core.Scope) core.Node {
			return core.Group{
				item(cx, download),
				core.Show{When: open.When, Then: func(cx *core.Scope) core.Node { return item(cx, open) }},
				core.Show{When: share.When, Then: func(cx *core.Scope) core.Node { return item(cx, share) }},
				item(cx, saveAs),
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Group{
				item(cx, download),
				core.Show{When: share.When, Then: func(cx *core.Scope) core.Node { return item(cx, share) }},
				item(cx, saveAs),
			}
		},
	}
}

func (a *App) makeDownloadItem(roomID id.RoomID, name, mime string) downloadItem {
	var roomName, roomAbbr string
	var roomAvatar id.ContentURIString
	var roomColor int
	a.store.WithRLock(func(st *state.Store) {
		if r := st.TimelineRoomLocked(roomID); r != nil {
			roomName = r.Name
			roomAbbr = r.Abbr
			roomAvatar = r.AvatarMXC
			roomColor = r.ColorIndex
		}
	})
	if roomName == "" {
		roomName = string(roomID)
		roomAbbr = state.AbbrFor(roomName)
		roomColor = state.ColorIndexFor(roomName)
	}

	return downloadItem{
		AccountID:     a.activeAccountKey(),
		Filename:      name,
		MIME:          mime,
		RoomID:        roomID,
		RoomName:      roomName,
		RoomAbbr:      roomAbbr,
		RoomAvatarMXC: roomAvatar,
		RoomColorIdx:  roomColor,
		Status:        downloadActive,
	}
}

// runDownload shows item in Transfers and runs save off the engine goroutine,
// with the folder it saves into: the user's Downloads folder as the system
// names it, XDG_DOWNLOAD_DIR on Linux, or "" for the media manager's
// ~/Downloads where it names none.
func (a *App) runDownload(item downloadItem, save func(dir string, progress func(int64, int64)) (string, error)) {
	a.runDownloadThen(item, save, nil)
}

// runDownloadThen is runDownload with an optional callback on the engine
// goroutine after the file is downloaded. With onDone set, the caller
// decides how to report the finished download.
func (a *App) runDownloadThen(item downloadItem, save func(dir string, progress func(int64, int64)) (string, error), onDone func(*core.Scope, downloadItem)) {
	for _, current := range a.listDownloads() {
		if current.key() == item.key() && current.Status == downloadActive {
			return
		}
	}
	a.upsertDownload(item)
	dir := a.downloadsDir()
	go func() {
		saved, err := save(dir, func(done, total int64) {
			a.postToRoot(func(*core.Scope) {
				cur := item
				cur.Downloaded, cur.Total = done, total
				a.upsertDownload(cur)
			})
		})
		openable := err == nil && safeToOpen(saved)
		a.postToRoot(func(cx *core.Scope) {
			cur := item
			if err != nil {
				cur.Status = downloadFailed
				cur.Error = err.Error()
				a.upsertDownload(cur)
				a.showErrorToast(err, locales.DlFailedDetail(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			cur.Status = downloadDone
			cur.Path = saved
			cur.Filename = filepath.Base(saved)
			cur.Openable = openable
			if info, err := os.Stat(saved); err == nil {
				cur.Downloaded, cur.Total = info.Size(), info.Size()
			}
			a.upsertDownload(cur)
			if onDone != nil {
				onDone(cx, cur)
				return
			}
			a.showToast(locales.DlSavedToast(cx, cur.Filename))
		})
	}()
}

func (a *App) downloadsDialog(cx *core.Scope) core.Node {
	hasFinished := func() bool {
		for _, it := range a.listDownloads() {
			if it.Status != downloadActive {
				return true
			}
		}
		return false
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.downloadsOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			a.downloadsOpen.Set(open)
		},
		TitleFunc:        func() string { return locales.DlTitle(cx) },
		Width:            uiPt(420),
		Height:           uiPt(460),
		MobileFullScreen: true,
		HeaderExtra: []core.Node{
			core.Show{
				When: hasFinished,
				Then: func(cx *core.Scope) core.Node {
					return a.adwCompactButton(cx, func() string { return locales.CommonClear(cx) }, adwButtonRegular, func() {
						a.clearFinishedDownloads()
					})
				},
			},
		},
		Body: []core.Node{
			// Scrollable download list or empty state
			core.Show{
				When: func() bool { return len(a.listDownloads()) > 0 || a.updateListed(cx) },
				Then: func(cx *core.Scope) core.Node {
					return core.Scroll{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Padding: core.All(uiPt(12)), Gap: uiPt(8)},
								Children: []core.Node{
									core.Show{When: func() bool { return a.updateListed(cx) }, Then: a.updateRow},
									core.Each(a.listDownloads, func(it downloadItem) string { return it.key() }, func(cx *core.Scope, item func() downloadItem, _ func() int) core.Node {
										return a.downloadRow(cx, item)
									}),
								},
							},
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							a.adwStatusPageFunc(cx, lucide.ArrowDownUp, func() string { return locales.DlNoTransfersTitle(cx) }, func() string { return locales.DlNoTransfersDesc(cx) }),
						},
					}
				},
			},
		},
	})
}

func (a *App) downloadRow(cx *core.Scope, item func() downloadItem) core.Node {
	statusSubtitle := func() string {
		it := item()
		if it.UploadID != 0 {
			return uploadTransferSubtitle(cx, it)
		}
		switch it.Status {
		case downloadActive:
			if it.ExportKey != "" && it.Total > 0 {
				return locales.StickerExportProgress(cx, fmt.Sprintf("%.0f", it.progressPct()))
			}
			if it.Total > 0 {
				return locales.DlProgress(cx, formatByteSize(it.Downloaded), formatByteSize(it.Total), fmt.Sprintf("%.0f", it.progressPct()))
			}
			if it.Downloaded > 0 {
				return formatByteSize(it.Downloaded)
			}
			return locales.AttachDownloading(cx)
		case downloadFailed:
			if it.Error != "" {
				return it.Error
			}
			return locales.DlFailed(cx)
		default:
			if it.Total > 0 {
				return locales.DlSavedWithSize(cx, formatByteSize(it.Total))
			}
			return locales.AttachSaved(cx)
		}
	}

	row := core.View{
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(10),
				Padding:      edgesXY(uiPt(12), uiPt(10)),
				CornerRadius: uiPt(10),
				Background:   p.Card,
				BorderWidth:  1,
				BorderColor:  p.Border,
			}
		},
		Children: []core.Node{
			// File icon
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Width:          core.Pt(uiPt(34)),
						Height:         core.Pt(uiPt(34)),
						CornerRadius:   uiPt(8),
						Background:     a.roles().Hover,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.FileText(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(16), Color: a.roles().TextSecondary}
						},
					},
				},
			},
			// Filename + "From/To <room icon> <room name>" + live progress / status
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(3)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return item().Filename },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   uiPt(13.5),
								FontWeight: core.FontWeightSemibold,
								Color:      a.roles().Text,
							}
						},
					},
					core.Show{
						When: func() bool { return item().RoomName != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								OnPress: func(core.PressEvent) {
									it := item()
									if it.AccountID != "" && it.AccountID != a.activeAccountKey() {
										if !a.switchAccount(it.AccountID) {
											return
										}
									}
									if it.RoomID != "" {
										a.openRoom(it.RoomID)
										a.downloadsOpen.Set(false)
									}
								},
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        uiPt(5),
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string {
											if item().UploadID != 0 {
												return locales.DlTo(cx)
											}
											return locales.DlFrom(cx)
										},
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(11.5), Color: a.roles().TextSubtle}
										},
									},
									a.adwAvatar(
										cx,
										func() id.ContentURIString { return item().RoomAvatarMXC },
										func() string { return item().RoomAbbr },
										func() int { return item().RoomColorIdx },
										uiPt(15), uiPt(999), uiPt(8.5),
									),
									core.Text{
										ContentFunc: func() string { return item().RoomName },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow:   1,
												MinWidth:   core.Pt(0),
												FontSize:   uiPt(11.5),
												FontWeight: core.FontWeightMedium,
												Color:      a.roles().TextSecondary,
											}
										},
									},
								},
							}
						},
					},
					core.Text{
						ContentFunc: statusSubtitle,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							p := a.roles()
							c := p.TextMuted
							if item().Status == downloadFailed {
								c = p.Danger
							}
							return core.Style{FontSize: uiPt(11.5), Color: c}
						},
					},
				},
			},
			// Trailing controls: ProgressRing while active, Open + Show in folder when done
			core.Show{
				When: func() bool { return item().Status == downloadActive },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Width: core.Pt(uiPt(28)), Height: core.Pt(uiPt(28)), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							nsui.ProgressRing{
								Value:         func() float32 { return item().progressPct() },
								Indeterminate: func() bool { return item().Total <= 0 },
								Size:          uiPt(20),
								LineWidth:     uiPt(2.2),
								Tint:          func() core.Color { return a.roles().Accent },
							},
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return item().Status == downloadDone && item().Path != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2)},
								Children: []core.Node{
									core.Show{
										When: func() bool { return item().Openable },
										Then: func(cx *core.Scope) core.Node {
											return a.adwIconButtonFunc(cx, lucide.ExternalLink, func() string { return locales.AttachOpenInAppLower(cx) }, nil, func() {
												a.openDownload(cx, item())
											})
										},
									},
									core.Show{
										When: func() bool { return isMobilePlatform(cx) },
										Then: func(cx *core.Scope) core.Node {
											return a.adwIconButtonFunc(cx, lucide.Share2, func() string { return locales.DlShare(cx) }, nil, func() {
												a.shareDownload(cx, item())
											})
										},
										Else: func(cx *core.Scope) core.Node {
											return a.adwIconButtonFunc(cx, lucide.FolderOpen, func() string { return locales.DlShowInFolderLower(cx) }, nil, func() {
												a.revealSavedFile(cx, item().Path)
											})
										},
									},
								},
							}
						},
					}
				},
			},
		},
	}

	return a.adwContextMenu(
		core.Style{},
		nil,
		row,
		core.Show{
			When: func() bool { return item().Status == downloadDone && item().Path != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.Group{
					core.Show{
						When: func() bool { return item().Openable },
						Then: func(cx *core.Scope) core.Node {
							return a.adwContextMenuItemFunc(lucide.ExternalLink, func() string { return locales.AttachOpenInApp(cx) }, func() {
								a.openDownload(cx, item())
							})
						},
					},
					core.Show{
						When: func() bool { return isMobilePlatform(cx) },
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								a.adwContextMenuItemFunc(lucide.Share2, func() string { return locales.DlShare(cx) }, func() {
									a.shareDownload(cx, item())
								}),
								a.adwContextMenuItemFunc(lucide.Save, func() string { return locales.AttachSaveAs(cx) }, func() {
									a.saveDownloadAs(cx, item())
								}),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return a.adwContextMenuItemFunc(lucide.FolderOpen, func() string { return locales.DlShowInFolder(cx) }, func() {
								a.revealSavedFile(cx, item().Path)
							})
						},
					},
					a.adwContextMenuSeparator(),
				}
			},
		},
		a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.AttachCopyFileName(cx) }, func() {
			if name := item().Filename; name != "" {
				cx.SetClipboard(name)
				a.showToast(locales.AttachCopiedFileName(cx))
			}
		}),
		core.Show{
			When: func() bool { return item().Status != downloadActive },
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.X, func() string { return locales.DlRemoveFromList(cx) }, func() {
					a.removeDownload(item().key())
				})
			},
		},
	)
}

// transferState holds the download and upload queues. downloads is the
// transfers list; composer uploads are mirrored into it.
type transferState struct {
	dlMu      sync.RWMutex
	downloads []downloadItem
	dlRev     *core.Signal[uint64]
	ulMu      sync.RWMutex
	uploads   []*pendingUpload
	ulNextID  int
	ulRev     *core.Signal[uint64]
	// ulListed is the state of each upload last written to the transfers list.
	ulListed map[int]uploadListing
}

// downloadsDir is the user's Downloads folder as the system names it, or ""
// where it names none. Mobile platforms have no user Downloads folder the
// app can write to, so downloads stay in the app's cache until saved or
// shared.
func (a *App) downloadsDir() string {
	cx := a.chatRootScope()
	if cx == nil {
		return ""
	}
	if isMobilePlatform(cx) {
		if base := cmp.Or(a.dirs.Cache, cx.CacheDir(), os.TempDir()); base != "" {
			return filepath.Join(base, "downloads")
		}
		return ""
	}
	dir, err := desktop.UserDir(cx, desktop.DownloadsDir)
	if err != nil {
		return ""
	}
	return dir
}
