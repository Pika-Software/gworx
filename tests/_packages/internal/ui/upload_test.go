package ui

import (
	"testing"

	"github.com/Pika-Software/gworx/internal/gmaops"
	"github.com/Pika-Software/gworx/internal/store"
	"github.com/Pika-Software/gworx/internal/workshop"
)

func TestLoadPublishedResetsSourceAndVisibility(t *testing.T) {
	a, _, _ := newResizeTestApp(t)
	u := a.upload
	u.itemID.OnChanged = nil // keep preview requests offline
	u.loadPublished(store.Published{ID: 1, Project: &gmaops.Project{SourceDir: "old", Title: "A", Category: "tool", Version: 4}})
	if u.build.version.Text != "5" {
		t.Fatal("saved project not loaded")
	}
	u.useGMA("old.gma", &gmaops.Project{Title: "A"})
	u.visibility.SetSelectedIndex(1)
	u.loadPublished(store.Published{ID: 2, Title: "B", Visibility: workshop.VisibilityPublic})
	if u.gmaPath.Text != "" || u.gmaProject != nil || u.build.sourceDir.Text != "" || u.build.title.Text != "" || u.build.category.Selected != "" {
		t.Fatal("previous item's source retained")
	}
	if u.visibility.SelectedIndex() != 0 {
		t.Fatal("update should keep Steam visibility")
	}
}
