// Package gmaops implements addon building and extraction on top of go-gma.
package gmaops

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/IGLOU-EU/go-wildcard/v2"
	"github.com/ulikunitz/xz/lzma"
	"github.com/unknown-gd/go-gma"

	"github.com/Pika-Software/gworx/internal/fsutil"
)

// Project describes how to build a GMA file.
type Project struct {
	Title           string   `json:"title"`
	Description     string   `json:"description,omitempty"`
	Author          string   `json:"author,omitempty"`
	Version         int32    `json:"version,omitempty"`
	Category        string   `json:"type"`
	Tags            []string `json:"tags"`
	RequiredContent []string `json:"required_content,omitempty"`
	SourceDir       string   `json:"source_dir,omitempty"`
	Ignore          []string `json:"ignore"`
	Output          string   `json:"output,omitempty"`
}

// Validate checks the metadata the way gmad/go-gma would.
func (p *Project) Validate() error {
	if strings.TrimSpace(p.Title) == "" {
		return errors.New("title is required")
	}
	if p.Version < 1 {
		return errors.New("addon version must be 1 or higher")
	}
	if p.SourceDir == "" {
		return errors.New("addon folder is required")
	}
	if st, err := os.Stat(p.SourceDir); err != nil {
		return err
	} else if !st.IsDir() {
		return fmt.Errorf("%s is not a folder", p.SourceDir)
	}

	desc := gma.Description{}
	desc.Reset()
	desc.Title = p.Title
	desc.Category = p.Category
	desc.Tags = p.Tags
	_, err := desc.ToJSON()
	return err
}

// ScanResult lists what a build would include.
type ScanResult struct {
	Included   []Entry
	Ignored    []string // matched an ignore wildcard
	Disallowed []string // rejected by the Garry's Mod whitelist
	TotalSize  int64
}

type Entry struct {
	Disk     string // absolute path on disk
	Internal string // path inside the addon (lowercase, forward slashes)
	Size     int64
}

func matchIgnore(patterns []string, rel string, name string) bool {
	for _, p := range patterns {
		p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
		if p == "" {
			continue
		}

		// Matching is case-insensitive, like the paths inside a GMA.
		lp := strings.ToLower(strings.TrimSuffix(p, "/"))
		if wildcard.Match(lp, strings.ToLower(rel)) || wildcard.Match(lp, strings.ToLower(name)) {
			return true
		}
	}
	return false
}

// Scan walks the source folder and classifies all files.
func Scan(p *Project) (*ScanResult, error) {
	res := &ScanResult{}
	root := filepath.Clean(p.SourceDir)
	seen := make(map[string]string)

	err := filepath.WalkDir(root, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if full == root {
			return nil
		}

		rel, err := filepath.Rel(root, full)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)

		if matchIgnore(p.Ignore, rel, d.Name()) {
			if d.IsDir() {
				res.Ignored = append(res.Ignored, rel+"/")
				return filepath.SkipDir
			}
			res.Ignored = append(res.Ignored, rel)
			return nil
		}

		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			res.Ignored = append(res.Ignored, rel)
			return nil
		}

		internal := strings.ToLower(path.Clean(strings.ReplaceAll(rel, "\\", "/")))
		if !filepath.IsLocal(filepath.FromSlash(internal)) || !gma.IsAllowedPath(internal) {
			res.Disallowed = append(res.Disallowed, rel)
			return nil
		}
		if previous, ok := seen[internal]; ok {
			return fmt.Errorf("%q and %q both map to archive path %q", previous, rel, internal)
		}
		seen[internal] = rel

		info, err := d.Info()
		if err != nil {
			return err
		}

		res.Included = append(res.Included, Entry{Disk: full, Internal: internal, Size: info.Size()})
		res.TotalSize += info.Size()
		return nil
	})

	if err != nil {
		return res, err
	}
	for _, entry := range res.Included {
		for dir := path.Dir(entry.Internal); dir != "."; dir = path.Dir(dir) {
			if file, ok := seen[dir]; ok {
				return res, fmt.Errorf("%q maps to archive file %q needed as a directory by %q", file, dir, seen[entry.Internal])
			}
		}
	}
	return res, nil
}

// go-gma uses go-pack's global CRC scratch buffer in AddFile and Write.
// Keep progress callbacks outside the lock.
var packMu sync.Mutex

// Build creates the GMA file described by p and returns its scan result.
// Files rejected by the whitelist are skipped (and reported), like gmad's -warninvalid.
func Build(p *Project, output string, progress func(done, total int)) (*ScanResult, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}

	scan, err := Scan(p)
	if err != nil {
		return nil, err
	}
	if len(scan.Included) == 0 {
		return scan, errors.New("no allowed files found in the addon folder")
	}

	addon := gma.Addon{}
	addon.Reset()

	meta := &addon.Metadata
	meta.Title = p.Title
	meta.Author = p.Author
	if meta.Author == "" {
		meta.Author = "unknown"
	}
	meta.Version = p.Version
	meta.RequiredContent = append([]string{}, p.RequiredContent...)

	meta.Description.Title = p.Title
	meta.Description.Category = p.Category
	meta.Description.Tags = append([]string{}, p.Tags...)
	meta.Description.Ignore = append([]string{}, p.Ignore...)

	total := len(scan.Included)
	for i, e := range scan.Included {
		packMu.Lock()
		err := addon.AddFile(e.Disk, e.Internal)
		packMu.Unlock()
		if err != nil {
			return scan, fmt.Errorf("%s: %w", e.Internal, err)
		}
		if progress != nil {
			progress(i+1, total)
		}
	}

	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return scan, err
	}

	tmpDir, err := os.MkdirTemp(filepath.Dir(output), ".gworx-build-*")
	if err != nil {
		return scan, err
	}
	defer os.RemoveAll(tmpDir)
	tmp := filepath.Join(tmpDir, "addon.gma")
	packMu.Lock()
	err = addon.Write(tmp)
	packMu.Unlock()
	if err != nil {
		return scan, err
	}

	return scan, os.Rename(tmp, output)
}

// Info is a summary of a GMA file.
type Info struct {
	Path            string
	Title           string
	Author          string
	Version         int32
	SteamID         uint64
	Timestamp       int64
	RequiredContent []string
	Legacy          bool
	Size            int64
	Files           []FileInfo
}

type FileInfo struct {
	Path string
	Size int64
}

type archive struct {
	gma.Addon
	file *os.File
}

func open(p string) (*archive, error) {
	file, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	a := &archive{Addon: gma.Addon{Location: p}, file: file}
	if err := a.read(); err != nil {
		a.close()
		return nil, err
	}
	return a, nil
}

func (a *archive) read() error {
	legacy, err := gma.IsLegacy(a.file)
	if err != nil {
		return err
	}
	if _, err := a.file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if legacy {
		reader, err := lzma.NewReader(a.file)
		if err != nil {
			return err
		}
		tmp, err := os.CreateTemp("", "gworx-*.gma")
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tmp, reader)
		a.file.Close()
		a.file, a.Location, a.Legacy = tmp, tmp.Name(), true
		if copyErr != nil {
			return copyErr
		}
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	if err := a.Addon.Read(a.file); err != nil {
		return err
	}
	for _, f := range a.Files {
		// Addon.Size excludes the trailing archive checksum.
		if f.DataPosition < 0 || f.DataPosition > a.Size || f.Size < 0 || f.Size > a.Size-f.DataPosition {
			return fmt.Errorf("%s: invalid file data range", f.Path)
		}
	}
	return nil
}

// entryReader limits reads to the validated range of one archive entry.
func (a *archive) entryReader(index int) *io.SectionReader {
	f := &a.Files[index]
	return io.NewSectionReader(a.file, f.DataPosition, f.Size)
}

func (a *archive) close() {
	a.file.Close()
	if a.Legacy {
		os.Remove(a.Location)
	}
}

func infoFrom(p string, a *gma.Addon) *Info {
	inf := &Info{
		Path:            p,
		Title:           a.Metadata.Title,
		Author:          a.Metadata.Author,
		Version:         a.Metadata.Version,
		SteamID:         a.Metadata.SteamID,
		Timestamp:       a.Metadata.Timestamp,
		RequiredContent: a.Metadata.RequiredContent,
		Legacy:          a.Legacy,
		Size:            a.Size,
	}
	for _, f := range a.Files {
		inf.Files = append(inf.Files, FileInfo{Path: f.Path, Size: f.Size})
	}
	return inf
}

// Inspect reads the header and file table of a GMA file.
func Inspect(p string) (*Info, error) {
	addon, err := open(p)
	if err != nil {
		return nil, err
	}
	defer addon.close()
	return infoFrom(p, &addon.Addon), nil
}

// DefaultReadLimit is the default cap for ReadFile.
const DefaultReadLimit = 256 << 10

// FileContent is one file read from a GMA without extracting the archive.
type FileContent struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Text      string `json:"text,omitempty"`
	Base64    string `json:"base64,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// ReadFile returns one file from a GMA. Paths are matched case-insensitively.
// Text is filled for valid UTF-8; otherwise Base64 is set. max <= 0 uses DefaultReadLimit.
func ReadFile(gmaPath, internal string, max int) (*FileContent, error) {
	if max <= 0 {
		max = DefaultReadLimit
	}
	want := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(internal), "\\", "/"))
	if want == "" {
		return nil, errors.New("file path is required")
	}

	addon, err := open(gmaPath)
	if err != nil {
		return nil, err
	}
	defer addon.close()

	for i := range addon.Files {
		f := &addon.Files[i]
		if strings.ToLower(strings.ReplaceAll(f.Path, "\\", "/")) != want {
			continue
		}
		limit := min(int64(max), f.Size)
		data := make([]byte, int(limit))
		if _, err := io.ReadFull(addon.entryReader(i), data); err != nil {
			return nil, fmt.Errorf("%s: %w", f.Path, err)
		}
		out := &FileContent{Path: f.Path, Size: f.Size, Truncated: limit < f.Size}
		if utf8.Valid(data) && !bytes.ContainsRune(data, 0) {
			out.Text = string(data)
		} else {
			out.Base64 = base64.StdEncoding.EncodeToString(data)
		}
		return out, nil
	}
	return nil, fmt.Errorf("%s is not in %s", internal, gmaPath)
}

// Normalize copies src to dst as a plain (non-LZMA) GMA file and returns its info.
func Normalize(src, dst string) (*Info, error) {
	addon, err := open(src)
	if err != nil {
		return nil, err
	}
	defer addon.close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, err
	}

	if err := fsutil.CopyFile(addon.Location, dst); err != nil {
		return nil, err
	}

	return Inspect(dst)
}

// ExtractOptions control Extract.
type ExtractOptions struct {
	VerifyCRC bool
	Progress  func(done, total int)
	// Warn receives non-fatal problems (bad checksums, unsafe paths).
	Warn func(string)
	// Created receives the destination-relative path of each newly written file.
	Created func(relative string)
	// Written tracks the staged file identity across its rename into place.
	Written func(relative, identity string, created bool)
}

// Extract unpacks every file of the GMA into dest and returns the number of files written.
func Extract(p, dest string, opt ExtractOptions) (int, error) {
	addon, err := open(p)
	if err != nil {
		return 0, err
	}
	defer addon.close()

	warn := opt.Warn
	if warn == nil {
		warn = func(string) {}
	}

	if err := os.MkdirAll(dest, 0o755); err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return 0, err
	}
	defer root.Close()

	written := 0
	total := len(addon.Files)

	for i := range addon.Files {
		f := &addon.Files[i]

		rel := path.Clean(strings.ReplaceAll(f.Path, "\\", "/"))
		local := filepath.FromSlash(rel)
		if local == "." || !filepath.IsLocal(local) {
			warn(fmt.Sprintf("skipped unsafe path %q", f.Path))
			continue
		}

		var data io.Reader = addon.entryReader(i)
		checksum := crc32.NewIEEE()
		if opt.VerifyCRC && f.Checksum != 0 {
			data = io.TeeReader(data, checksum)
		}
		created, err := extractFile(root, local, data, f.Size, opt.Written)
		if err != nil {
			return written, fmt.Errorf("%s: %w", f.Path, err)
		}
		if opt.VerifyCRC && f.Checksum != 0 && checksum.Sum32() != f.Checksum {
			warn(fmt.Sprintf("checksum mismatch: %s", f.Path))
		}
		if created && opt.Created != nil {
			opt.Created(local)
		}

		written++
		if opt.Progress != nil {
			opt.Progress(i+1, total)
		}
	}

	return written, nil
}

func extractFile(root *os.Root, local string, data io.Reader, size int64, written func(string, string, bool)) (bool, error) {
	dir := filepath.Dir(local)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	tmp := filepath.Join(dir, ".gworx-"+rand.Text())
	out, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return false, err
	}
	defer root.Remove(tmp)
	_, copyErr := io.CopyN(out, data, size)
	if err := errors.Join(copyErr, out.Close()); err != nil {
		return false, err
	}
	var id string
	if written != nil {
		id, err = fsutil.Identity(root, tmp)
		if err != nil {
			return false, err
		}
	}
	_, err = root.Lstat(local)
	created := errors.Is(err, os.ErrNotExist)
	if err != nil && !created {
		return false, err
	}
	if err := root.Rename(tmp, local); err != nil {
		return false, err
	}
	if written != nil {
		written(local, id, created)
	}
	return created, nil
}

// addonJSON mirrors gmad's addon.json.
type addonJSON struct {
	Title  string   `json:"title"`
	Type   string   `json:"type"`
	Tags   []string `json:"tags"`
	Ignore []string `json:"ignore"`
	// GWorX extras (ignored by gmad)
	Description     string   `json:"description,omitempty"`
	Author          string   `json:"author,omitempty"`
	Version         int32    `json:"version,omitempty"`
	RequiredContent []string `json:"required_content,omitempty"`
}

// LoadAddonJSON reads <dir>/addon.json into a project.
func LoadAddonJSON(dir string) (*Project, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "addon.json"))
	if err != nil {
		return nil, err
	}

	var a addonJSON
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}

	tags := make([]string, 0, len(a.Tags))
	for _, t := range a.Tags {
		tags = append(tags, strings.ToLower(t))
	}

	return &Project{
		Title:           a.Title,
		Description:     a.Description,
		Author:          a.Author,
		Version:         a.Version,
		Category:        strings.ToLower(a.Type),
		Tags:            tags,
		RequiredContent: a.RequiredContent,
		SourceDir:       dir,
		Ignore:          a.Ignore,
	}, nil
}

// SaveAddonJSON writes the project's metadata to <SourceDir>/addon.json.
func SaveAddonJSON(p *Project) error {
	a := addonJSON{
		Title:           p.Title,
		Type:            p.Category,
		Tags:            p.Tags,
		Ignore:          p.Ignore,
		Description:     p.Description,
		Author:          p.Author,
		Version:         p.Version,
		RequiredContent: p.RequiredContent,
	}

	raw, err := json.MarshalIndent(&a, "", "\t")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(p.SourceDir, "addon.json"), raw, 0o644)
}

// VerifyResult reports the CRC check of every file in a GMA.
type VerifyResult struct {
	// OK[i] is false when file i's data doesn't match its stored CRC32.
	// Files without a stored checksum (0) count as OK.
	OK  []bool
	Bad int
}

// Verify checks the CRC32 of every file in the GMA.
func Verify(p string, progress func(done, total int)) (*VerifyResult, error) {
	addon, err := open(p)
	if err != nil {
		return nil, err
	}
	defer addon.close()

	res := &VerifyResult{OK: make([]bool, len(addon.Files))}
	for i := range addon.Files {
		f := &addon.Files[i]
		ok := true
		if f.Checksum != 0 {
			hash := crc32.NewIEEE()
			if _, err := io.CopyN(hash, addon.entryReader(i), f.Size); err != nil {
				return nil, fmt.Errorf("%s: %w", f.Path, err)
			}
			ok = hash.Sum32() == f.Checksum
		}
		res.OK[i] = ok
		if !ok {
			res.Bad++
		}
		if progress != nil {
			progress(i+1, len(addon.Files))
		}
	}
	return res, nil
}
