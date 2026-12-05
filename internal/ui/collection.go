package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/Pika-Software/gworx/internal/workshop"
)

type collectionPicker struct {
	object              fyne.CanvasObject
	checks              []*widget.Check
	selectAll, download *widget.Button
}

func newCollectionPicker(items []workshop.Item, submit func([]uint64)) *collectionPicker {
	p := &collectionPicker{}
	rows := make([]fyne.CanvasObject, 0, len(items))
	count := 0
	p.download = widget.NewButton("Download selected", func() {
		var ids []uint64
		for i, check := range p.checks {
			if check.Checked {
				ids = append(ids, items[i].ID)
			}
		}
		if len(ids) > 0 {
			submit(ids)
		}
	})
	p.download.Disable()
	for _, item := range items {
		label := fmt.Sprintf("Workshop item %d", item.ID)
		if item.Title != "" {
			label = fmt.Sprintf("%s (%d)", item.Title, item.ID)
		}
		check := widget.NewCheck(label, func(on bool) {
			if on {
				count++
			} else {
				count--
			}
			if count > 0 {
				p.download.Enable()
			} else {
				p.download.Disable()
			}
		})
		p.checks = append(p.checks, check)
		rows = append(rows, check)
	}
	setAll := func(value bool) {
		for _, check := range p.checks {
			check.SetChecked(value)
		}
	}
	p.selectAll = widget.NewButton("Select all", func() { setAll(true) })
	clear := widget.NewButton("Deselect all", func() { setAll(false) })
	header := container.NewVBox(widget.NewLabel(fmt.Sprintf("Collection · %d addons", len(items))), container.NewHBox(p.selectAll, clear, p.download))
	p.object = container.NewBorder(header, nil, nil, nil, container.NewScroll(container.NewVBox(rows...)))
	return p
}
