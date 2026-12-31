package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Pika-Software/gworx/internal/gmaops"
	"github.com/Pika-Software/gworx/internal/workshop"
)

func splitList(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func ParseVisibility(s string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "keep":
		return workshop.VisibilityKeep, nil
	case "public", "0":
		return workshop.VisibilityPublic, nil
	case "friends", "friendsonly", "friends-only", "1":
		return workshop.VisibilityFriendsOnly, nil
	case "private", "2":
		return workshop.VisibilityPrivate, nil
	case "unlisted", "3":
		return workshop.VisibilityUnlisted, nil
	}
	return 0, fmt.Errorf("unknown visibility %q (public, friends, private, unlisted)", s)
}

// ProjectOptions describes overrides for addon.json shared by CLI and MCP.
type ProjectOptions struct {
	Folder, Output              string
	Title, Description, Author  string
	Type, Tags, Require, Ignore string
	Version                     int
	NoDefaultIgnore             bool
}

func (s *Service) Project(in ProjectOptions) (*gmaops.Project, error) {
	if strings.TrimSpace(in.Folder) == "" {
		return nil, errors.New("folder is required")
	}
	abs, err := filepath.Abs(in.Folder)
	if err != nil {
		return nil, err
	}
	p, err := gmaops.LoadAddonJSON(abs)
	if errors.Is(err, os.ErrNotExist) {
		p = &gmaops.Project{SourceDir: abs}
	} else if err != nil {
		return nil, fmt.Errorf("addon.json: %w", err)
	}
	p.SourceDir = abs

	var ignore []string
	if !in.NoDefaultIgnore {
		ignore = slices.Clone(s.Cfg.DefaultIgnore)
	}
	for _, i := range append(p.Ignore, splitList(in.Ignore)...) {
		if !slices.Contains(ignore, i) {
			ignore = append(ignore, i)
		}
	}
	p.Ignore = ignore

	if in.Title != "" {
		p.Title = in.Title
	}
	if in.Description != "" {
		p.Description = in.Description
	}
	if in.Author != "" {
		p.Author = in.Author
	}
	if p.Author == "" {
		p.Author = s.DefaultAuthor()
	}
	if in.Version > 0 {
		p.Version = int32(in.Version)
	}
	if p.Version < 1 {
		p.Version = 1
	}
	if in.Type != "" {
		p.Category = strings.ToLower(in.Type)
	}
	if in.Tags != "" {
		p.Tags = nil
		for _, t := range splitList(in.Tags) {
			p.Tags = append(p.Tags, strings.ToLower(t))
		}
	}
	if in.Require != "" {
		p.RequiredContent = nil
		for _, r := range splitList(in.Require) {
			id, err := workshop.ParseID(r)
			if err != nil {
				return nil, err
			}
			p.RequiredContent = append(p.RequiredContent, strconv.FormatUint(id, 10))
		}
	}
	if p.Title == "" {
		p.Title = filepath.Base(abs)
	}
	if in.Output != "" {
		p.Output = in.Output
	}
	return p, p.Validate()
}

// PrepareUpload resolves an explicit source or reuses the last successful upload.
func (s *Service) PrepareUpload(req workshop.UploadRequest, path string, in ProjectOptions) (UploadOptions, error) {
	rec, known := s.Store.GetPublished(req.ID)
	if req.ID != 0 && known && req.PreviewPath == "" {
		req.PreviewPath = rec.PreviewPath
	}
	opt := UploadOptions{Request: req}
	switch {
	case path != "":
		abs, err := filepath.Abs(path)
		if err != nil {
			return opt, err
		}
		st, err := os.Stat(abs)
		if err != nil {
			return opt, err
		}
		if !st.IsDir() {
			opt.Request.GMAPath = abs
			return opt, nil
		}
		in.Folder = abs
		opt.Project, err = s.Project(in)
		if err != nil {
			return opt, err
		}
	case req.ID != 0 && known && rec.Project != nil:
		p := *rec.Project
		opt.Project = &p
	case req.ID != 0 && known && rec.GMAPath != "":
		opt.Request.GMAPath = rec.GMAPath
		return opt, nil
	default:
		return opt, ErrMissingSource
	}
	opt.Build = true
	opt.Request.GMAPath = s.BuildOutput(opt.Project)
	return opt, nil
}

var ErrMissingSource = errors.New("give a GMA file or an addon folder")
