package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"github.com/Pika-Software/gworx/internal/config"
	"github.com/Pika-Software/gworx/internal/store"
)

func TestWindowMinSizeStaysShrinkable(t *testing.T) {
	a, win, content := newResizeTestApp(t)

	win.Resize(fyne.NewSize(1000, 720))
	content.Refresh()
	base := content.MinSize()
	if base.Width > 700 {
		t.Fatalf("default min width %.1f is too wide to shrink a 1000px window", base.Width)
	}
	if base.Height > 500 {
		t.Fatalf("default min height %.1f is too tall to shrink a 720px window", base.Height)
	}

	for _, size := range []fyne.Size{
		fyne.NewSize(700, 500),
		fyne.NewSize(480, 360),
		fyne.NewSize(360, 280),
	} {
		win.Resize(size)
		content.Refresh()
		min := content.MinSize()
		if min.Width > 700 {
			t.Errorf("after resize to %v, min width %.1f still blocks shrinking", size, min.Width)
		}
		if min.Height > base.Height+48 {
			t.Errorf("narrowing to %v raised min height from %.1f to %.1f", size, base.Height, min.Height)
		}
		if min.Height > 520 {
			t.Errorf("after resize to %v, min height %.1f is too tall to shrink the window", size, min.Height)
		}
	}

	long := strings.Repeat("Workshop description without a short wrap point ", 40)
	a.download.title.SetText("A very long Garry's Mod workshop addon title that wraps onto many lines when the window is narrow")
	a.download.meta.SetText(long)
	a.download.desc.Set(strings.Repeat("Description line with several words.\n", 80))
	a.mine.details.SetText(long)
	a.mine.desc.Set(long)
	a.history.details.SetText(long)
	a.history.desc.Set(long)
	a.extract.verifyInfo.SetText(long)

	for i := range a.tabs.Items {
		a.tabs.SelectIndex(i)
		for _, size := range []fyne.Size{fyne.NewSize(1000, 720), fyne.NewSize(480, 360), fyne.NewSize(360, 280)} {
			win.Resize(size)
			content.Refresh()
			min := content.MinSize()
			if min.Width > 700 {
				t.Errorf("tab %d at %v min width %.1f", i, size, min.Width)
			}
			if min.Height > 520 {
				t.Errorf("tab %d at %v min height %.1f, too tall to shrink the window", i, size, min.Height)
			}
		}
	}
}

func TestWorkshopResizeOnlyLaysOutSelectedPage(t *testing.T) {
	a, win, _ := newResizeTestApp(t)
	a.download.desc.Set(strings.Repeat("A Workshop description that wraps across multiple lines.\n", 100))
	win.Resize(fyne.NewSize(1000, 720))
	before := a.download.desc.Object().Size()

	a.workshopTabs.SelectIndex(1) // Upload
	win.Resize(fyne.NewSize(700, 500))
	if got := a.download.desc.Object().Size(); got != before {
		t.Errorf("hidden download description resized from %v to %v", before, got)
	}

	a.workshopTabs.SelectIndex(0) // Download
	if got := a.download.desc.Object().Size(); got.Width >= before.Width {
		t.Errorf("selected description width = %v, want less than %v", got.Width, before.Width)
	}
}

func newResizeTestApp(t *testing.T) (*App, fyne.Window, fyne.CanvasObject) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fa := test.NewApp()
	fa.Settings().SetTheme(AppTheme())
	t.Cleanup(fa.Quit)

	cfg := &config.Config{Settings: config.Settings{
		Backend: config.BackendSteamworks,
		DataDir: t.TempDir(),
	}}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	win := fa.NewWindow("resize")
	a := New(fa, win, cfg, st)
	content := a.Content()
	win.SetContent(content)
	return a, win, content
}
