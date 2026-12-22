package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/Pika-Software/gworx/internal/core"
	"github.com/Pika-Software/gworx/internal/store"
	"github.com/Pika-Software/gworx/internal/workshop"
)

type downloadPage struct {
	a *App

	input   *widget.Entry
	extract *widget.Check
	preview *thumb
	title   *widget.Label
	meta    *widget.Label
	desc    *descBox
	body    *fyne.Container

	download     *widget.Button
	selection    *fyne.Container
	details      fyne.CanvasObject
	resolvedID   uint64
	cancelLookup context.CancelFunc
	infoSeq      int
	shownID      uint64
}

func newDownloadPage(a *App) *downloadPage {
	d := &downloadPage{a: a}

	d.input = widget.NewEntry()
	d.input.SetPlaceHolder("https://steamcommunity.com/sharedfiles/filedetails/?id=...  or  123456789")
	d.input.OnSubmitted = func(string) { d.fetchInfo() }

	d.extract = widget.NewCheck("Extract files to the uploads folder", nil)
	d.extract.SetChecked(a.cfg.AutoExtract)

	d.preview = newThumb(160)
	d.preview.Hide()
	a.previews.subscribe(func() {
		if d.shownID != 0 {
			setThumb(d.preview, a.previews.workshop(d.shownID))
		}
	})

	d.title = widget.NewLabel("")
	d.title.TextStyle.Bold = true
	d.title.Wrapping = fyne.TextWrapWord
	d.title.Selectable = true
	d.meta = wrapLabel("Paste a Workshop link or ID and press Enter to see the addon or collection.")
	d.desc = newDescBox()
	d.desc.onChange = func() {
		if d.body != nil {
			d.body.Refresh()
		}
	}

	d.selection = container.NewStack()
	d.selection.Hide()
	d.download = widget.NewButtonWithIcon("Download", theme.DownloadIcon(), func() { d.lookup(true) })
	d.download.Importance = widget.HighImportance
	d.input.OnChanged = func(string) {
		d.infoSeq++
		if d.cancelLookup != nil {
			d.cancelLookup()
		}
		d.shownID, d.resolvedID = 0, 0
		d.selection.Hide()
		d.selection.RemoveAll()
		d.download.Show()
		d.preview.Hide()
		d.title.SetText("")
		d.meta.SetText("")
		d.desc.Set("")
		if d.details != nil {
			d.details.Show()
		}
	}
	return d
}

func (d *downloadPage) setID(id uint64) {
	d.input.SetText(strconv.FormatUint(id, 10))
	d.fetchInfo()
}

// fetchInfo shows public item details from the Steam Web API.
func (d *downloadPage) fetchInfo() { d.lookup(false) }

func (d *downloadPage) lookup(start bool) {
	id, err := workshop.ParseID(d.input.Text)
	if err != nil {
		d.a.showError(err)
		return
	}

	if start && d.resolvedID == id {
		d.run([]uint64{id})
		return
	}
	if d.cancelLookup != nil {
		d.cancelLookup()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	d.cancelLookup = cancel
	d.infoSeq++
	seq := d.infoSeq
	d.title.SetText(fmt.Sprintf("Loading %d...", id))
	d.meta.SetText("")
	d.desc.Set("")
	d.shownID = id
	setThumb(d.preview, d.a.previews.workshop(id))
	d.preview.Show()

	go func() {
		defer cancel()

		target, err := workshop.ResolveDownload(ctx, id)

		fyne.Do(func() {
			if seq != d.infoSeq {
				return
			}
			if err != nil {
				d.title.SetText(fmt.Sprintf("Item %d", id))
				d.meta.SetText("Could not load details: " + err.Error())
				if start && !target.IsCollection {
					dialog.ShowConfirm("Workshop lookup failed", fmt.Sprintf("Could not check item %d. Try downloading it as a single addon?", id), func(ok bool) {
						if ok && seq == d.infoSeq {
							d.run([]uint64{id})
						}
					}, d.a.win)
				}
				return
			}
			it := target.Item
			d.title.SetText(it.Title)

			var b strings.Builder
			fmt.Fprintf(&b, "ID: %d", it.ID)
			if it.FileSize > 0 {
				fmt.Fprintf(&b, "   Size: %s", core.HumanSize(it.FileSize))
			}
			if it.Updated > 0 {
				fmt.Fprintf(&b, "   Updated: %s", time.Unix(it.Updated, 0).Format(time.DateOnly))
			}
			if len(it.Tags) > 0 {
				fmt.Fprintf(&b, "\nTags: %s", strings.Join(it.Tags, ", "))
			}
			d.meta.SetText(b.String())
			d.desc.Set(it.Description)
			if target.IsCollection {
				d.showCollection(target.Members)
			} else {
				d.selection.Hide()
				d.details.Show()
				d.download.Show()
				d.resolvedID = id
				if start {
					d.run([]uint64{id})
				}
			}
			if d.body != nil {
				d.body.Refresh()
			}
		})
	}()
}

func (d *downloadPage) showCollection(items []workshop.Item) {
	d.resolvedID = 0
	d.download.Hide()
	d.details.Hide()
	d.selection.RemoveAll()
	d.selection.Add(newCollectionPicker(items, d.run).object)
	d.selection.Show()
}

func (d *downloadPage) run(ids []uint64) {
	extract := d.extract.Checked
	var rec store.Download

	title := fmt.Sprintf("Download %d", ids[0])
	if len(ids) > 1 {
		title = fmt.Sprintf("Download %d addons", len(ids))
	}
	d.a.runTask(title, func(t *task) error {
		for i, id := range ids {
			if err := t.ctx.Err(); err != nil {
				return err
			}
			t.log(fmt.Sprintf("Downloading %d (%d/%d)", id, i+1, len(ids)))
			var err error
			rec, err = d.a.svc.Download(t.ctx, id, core.DownloadOptions{Extract: extract}, t.reporter())
			if err != nil {
				return fmt.Errorf("item %d (%d of %d completed): %w", id, i, len(ids), err)
			}
		}
		return nil
	}, func() {
		target := rec.ExtractedPath
		if target == "" {
			target = filepath.Dir(rec.GMAPath)
		}
		msg := fmt.Sprintf("%s\n\nGMA: %s", rec.Title, rec.GMAPath)
		if rec.ExtractedPath != "" {
			msg += "\nFiles: " + rec.ExtractedPath
		}
		if len(ids) > 1 {
			target = d.a.cfg.Downloads()
			if extract {
				target = d.a.cfg.Uploads()
			}
			msg = fmt.Sprintf("Downloaded %d addons.", len(ids))
		}
		dialog.NewCustomConfirm("Download complete", "Open folder", "Close", wrapLabel(msg), func(open bool) {
			if open {
				d.a.openPath(target)
			}
		}, d.a.win).Show()
	})
}

func (d *downloadPage) object() fyne.CanvasObject {
	infoBtn := widget.NewButtonWithIcon("", theme.SearchIcon(), d.fetchInfo)
	top := container.NewVBox(
		widget.NewLabel("Workshop link or ID"),
		container.NewBorder(nil, nil, nil, infoBtn, d.input),
		container.NewHBox(d.extract),
		container.NewHBox(d.download,
			widget.NewButtonWithIcon("Open downloads", theme.FolderIcon(), func() {
				os.MkdirAll(d.a.cfg.Downloads(), 0o755)
				d.a.openPath(d.a.cfg.Downloads())
			}),
			widget.NewButtonWithIcon("Open uploads", theme.FolderIcon(), func() {
				os.MkdirAll(d.a.cfg.Uploads(), 0o755)
				d.a.openPath(d.a.cfg.Uploads())
			}),
		),
		widget.NewSeparator(),
	)

	info := newCappedVScroll(container.NewVBox(d.title, d.meta), 120, 140)
	card := container.NewBorder(nil, nil, container.NewVBox(d.preview), nil, info)
	d.details = container.NewBorder(widget.NewLabel("Description"), nil, nil, nil, d.desc.Object())
	d.body = container.NewBorder(card, nil, nil, nil, container.NewStack(d.details, d.selection))

	return container.NewBorder(top, nil, nil, nil, d.body)
}
