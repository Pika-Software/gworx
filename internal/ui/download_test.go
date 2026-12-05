package ui

import (
	"slices"
	"testing"

	"fyne.io/fyne/v2/test"
	"github.com/Pika-Software/gworx/internal/config"
	"github.com/Pika-Software/gworx/internal/workshop"
)

func TestCollectionDownloadSelection(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	var got []uint64
	picker := newCollectionPicker([]workshop.Item{
		{ID: 10, Title: "Map"}, {ID: 20, Title: "Models"}, {ID: 30, Title: "Sounds"},
	}, func(ids []uint64) { got = ids })
	if !picker.download.Disabled() {
		t.Fatal("empty selection can download")
	}
	test.Tap(picker.checks[1])
	test.Tap(picker.download)
	if !slices.Equal(got, []uint64{20}) {
		t.Fatalf("single selection = %v", got)
	}
	test.Tap(picker.selectAll)
	test.Tap(picker.download)
	if !slices.Equal(got, []uint64{10, 20, 30}) {
		t.Fatalf("all = %v", got)
	}
	test.Tap(picker.checks[1])
	test.Tap(picker.download)
	if !slices.Equal(got, []uint64{10, 30}) {
		t.Fatalf("partial selection = %v", got)
	}
}

func TestEditingDownloadInputClearsCollectionSelection(t *testing.T) {
	fa := test.NewApp()
	defer fa.Quit()
	d := newDownloadPage(&App{cfg: &config.Config{}, previews: newPreviewCache()})
	d.object()
	d.input.SetText("123")
	d.showCollection([]workshop.Item{{ID: 10, Title: "Map"}})
	if d.download.Visible() {
		t.Fatal("collection exposes single-item download")
	}
	d.input.SetText("456")
	if !d.download.Visible() || d.selection.Visible() {
		t.Fatal("new input retained previous collection")
	}
}
