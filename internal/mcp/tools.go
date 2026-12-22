package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Pika-Software/gworx/internal/config"
	"github.com/Pika-Software/gworx/internal/core"
	"github.com/Pika-Software/gworx/internal/gmaops"
	"github.com/Pika-Software/gworx/internal/server"
	"github.com/Pika-Software/gworx/internal/serverd"
	"github.com/Pika-Software/gworx/internal/store"
	"github.com/Pika-Software/gworx/internal/workshop"
)

type emptyIn struct{}

func (h *host) registerStatus(server *sdk.Server) {
	addTool(h, server, "gworx_status",
		"Report GWorX version, Workshop backend, data folders, and whether steamcmd and the Steam API look available.",
		h.status)
	addTool(h, server, "gworx_config",
		"Read GWorX config. Secrets (web_api_key, steam_account_token) are masked.",
		h.configGet)
	addTool(h, server, "gworx_config_set",
		"Set one config key. Use the same keys as gworx config, for example backend, data_dir, auto_extract.",
		h.configSet)
}

type statusOut struct {
	Version              string   `json:"version"`
	Backend              string   `json:"backend"`
	SteamUsername        string   `json:"steam_username,omitempty"`
	DefaultAuthor        string   `json:"default_author,omitempty"`
	AutoExtract          bool     `json:"auto_extract"`
	AnonymousDownloads   bool     `json:"anonymous_downloads"`
	DataDir              string   `json:"data_dir"`
	DownloadsDir         string   `json:"downloads_dir"`
	UploadsDir           string   `json:"uploads_dir"`
	BuildsDir            string   `json:"builds_dir"`
	ServersDir           string   `json:"servers_dir"`
	ConfigDir            string   `json:"config_dir"`
	SteamCMD             string   `json:"steamcmd,omitempty"`
	SteamAPI             []string `json:"steam_api,omitempty"`
	HasWebAPIKey         bool     `json:"has_web_api_key"`
	HasSteamAccountToken bool     `json:"has_steam_account_token"`
	Serverd              bool     `json:"serverd"`
}

func (h *host) status(context.Context, *sdk.CallToolRequest, emptyIn) (statusOut, error) {
	steamcmd := h.cfg.SteamCMDPath
	if steamcmd == "" {
		steamcmd = workshop.FindSteamCMD(h.cfg.SteamCMDDir())
	}
	_, serverdErr := serverd.Connect()
	return statusOut{
		Version:              h.version,
		Backend:              string(h.cfg.Backend),
		SteamUsername:        h.cfg.SteamUsername,
		DefaultAuthor:        h.cfg.DefaultAuthor,
		AutoExtract:          h.cfg.AutoExtract,
		AnonymousDownloads:   h.cfg.AnonymousDownloads,
		DataDir:              h.cfg.DataDir,
		DownloadsDir:         h.cfg.Downloads(),
		UploadsDir:           h.cfg.Uploads(),
		BuildsDir:            h.cfg.Builds(),
		ServersDir:           h.cfg.Servers(),
		ConfigDir:            config.Dir(),
		SteamCMD:             steamcmd,
		SteamAPI:             workshop.FindSteamAPI(),
		HasWebAPIKey:         h.cfg.WebAPIKey != "",
		HasSteamAccountToken: h.cfg.SteamAccountToken != "",
		Serverd:              serverdErr == nil,
	}, nil
}

type configOut struct {
	Path   string         `json:"path"`
	Config map[string]any `json:"config"`
}

func (h *host) configGet(context.Context, *sdk.CallToolRequest, emptyIn) (configOut, error) {
	m, err := configMap(h.cfg, true)
	if err != nil {
		return configOut{}, err
	}
	return configOut{Path: filepath.Join(config.Dir(), "config.json"), Config: m}, nil
}

type configSetIn struct {
	Key   string `json:"key" jsonschema:"config key"`
	Value string `json:"value" jsonschema:"new value; lists are comma separated"`
}

func (h *host) configSet(_ context.Context, _ *sdk.CallToolRequest, in configSetIn) (configOut, error) {
	if in.Key == "" {
		return configOut{}, errors.New("key is required")
	}
	if err := setConfigKey(h.cfg, in.Key, in.Value); err != nil {
		return configOut{}, err
	}
	return h.configGet(context.Background(), nil, emptyIn{})
}

func (h *host) registerWorkshop(server *sdk.Server) {
	addTool(h, server, "workshop_lookup",
		"Resolve a Workshop ID or URL. Returns public details and, for collections, the member addons.",
		h.workshopLookup)
	addTool(h, server, "workshop_download",
		"Download Workshop addons. Collections need download_all or a prior workshop_lookup plus member ids.",
		h.workshopDownload)
	addTool(h, server, "workshop_history",
		"List addons downloaded with GWorX.",
		h.workshopHistory)
	addTool(h, server, "workshop_history_remove",
		"Remove a download from history. Set delete_files to also delete the GMA and extracted folder.",
		h.workshopHistoryRemove)
	addTool(h, server, "workshop_history_clear",
		"Clear download history. Files on disk are kept. Requires confirm=true.",
		h.workshopHistoryClear)
	addTool(h, server, "workshop_published",
		"List addons recorded as published by this GWorX install.",
		h.workshopPublished)
	addTool(h, server, "workshop_published_refresh",
		"Import published items from Steamworks or the Steam Web API.",
		h.workshopPublishedRefresh)
	addTool(h, server, "workshop_published_add",
		"Record an existing Workshop item in the published list.",
		h.workshopPublishedAdd)
	addTool(h, server, "workshop_forget",
		"Remove an item from the local published list. The Workshop item is kept.",
		h.workshopForget)
	addTool(h, server, "workshop_upload",
		"Upload a GMA, or build a folder and upload it. Leave id empty to create a new item. New items need a preview image. steamcmd uploads need a cached login from gworx login.",
		h.workshopUpload)
	addTool(h, server, "workshop_delete",
		"Permanently delete a Workshop item. Steamworks only. Requires confirm=true.",
		h.workshopDelete)
}

type idIn struct {
	ID string `json:"id" jsonschema:"Workshop id or URL"`
}

type lookupOut struct {
	ID           uint64          `json:"id"`
	URL          string          `json:"url"`
	Title        string          `json:"title"`
	Description  string          `json:"description,omitempty"`
	FileSize     int64           `json:"file_size,omitempty"`
	Updated      int64           `json:"updated,omitempty"`
	Visibility   int             `json:"visibility"`
	Tags         []string        `json:"tags,omitempty"`
	IsCollection bool            `json:"is_collection"`
	Members      []workshop.Item `json:"members,omitempty"`
}

func (h *host) workshopLookup(ctx context.Context, _ *sdk.CallToolRequest, in idIn) (lookupOut, error) {
	id, err := parseID(in.ID)
	if err != nil {
		return lookupOut{}, err
	}
	target, err := workshop.ResolveDownload(ctx, id)
	if err != nil {
		return lookupOut{}, err
	}
	it := target.Item
	return lookupOut{
		ID:           it.ID,
		URL:          workshop.ItemURL(it.ID),
		Title:        it.Title,
		Description:  it.Description,
		FileSize:     it.FileSize,
		Updated:      it.Updated,
		Visibility:   it.Visibility,
		Tags:         it.Tags,
		IsCollection: target.IsCollection,
		Members:      target.Members,
	}, nil
}

type downloadIn struct {
	IDs         []string `json:"ids" jsonschema:"Workshop ids or URLs"`
	Extract     *bool    `json:"extract,omitempty" jsonschema:"extract into the uploads folder; default from config"`
	ExtractDir  string   `json:"extract_dir,omitempty" jsonschema:"extract folder; only valid with a single addon"`
	DownloadAll bool     `json:"download_all,omitempty" jsonschema:"if an id is a collection, download every member"`
}

type downloadOut struct {
	Items []store.Download `json:"items"`
	Log   []string         `json:"log,omitempty"`
}

func (h *host) workshopDownload(ctx context.Context, req *sdk.CallToolRequest, in downloadIn) (downloadOut, error) {
	ids, err := parseIDs(in.IDs)
	if err != nil {
		return downloadOut{}, err
	}
	extract := h.cfg.AutoExtract
	if in.Extract != nil {
		extract = *in.Extract
	}
	if in.ExtractDir != "" {
		extract = true
	}

	var resolved []uint64
	for _, id := range ids {
		target, err := workshop.ResolveDownload(ctx, id)
		if err != nil {
			resolved = append(resolved, id)
			continue
		}
		if !target.IsCollection {
			resolved = append(resolved, id)
			continue
		}
		if !in.DownloadAll {
			return downloadOut{}, fmt.Errorf("%d is a collection with %d addons; call workshop_lookup and pass member ids, or set download_all", id, len(target.Members))
		}
		for _, m := range target.Members {
			resolved = append(resolved, m.ID)
		}
	}
	if in.ExtractDir != "" && len(resolved) > 1 {
		return downloadOut{}, errors.New("extract_dir can only be used with a single addon")
	}

	buf, reporter := h.reporter(ctx, req)
	var items []store.Download
	for _, id := range resolved {
		rec, err := h.svc.Download(ctx, id, core.DownloadOptions{Extract: extract, ExtractDir: in.ExtractDir}, reporter)
		if err != nil {
			return downloadOut{Items: items, Log: buf.list()}, fmt.Errorf("%d: %w", id, err)
		}
		items = append(items, rec)
	}
	return downloadOut{Items: items, Log: buf.list()}, nil
}

type historyOut struct {
	Items []store.Download `json:"items"`
}

func (h *host) workshopHistory(context.Context, *sdk.CallToolRequest, emptyIn) (historyOut, error) {
	return historyOut{Items: h.svc.Store.Downloads()}, nil
}

type historyRemoveIn struct {
	ID          string `json:"id"`
	DeleteFiles bool   `json:"delete_files,omitempty"`
	Confirm     bool   `json:"confirm,omitempty" jsonschema:"required when delete_files is true"`
}

func (h *host) workshopHistoryRemove(_ context.Context, _ *sdk.CallToolRequest, in historyRemoveIn) (historyOut, error) {
	id, err := parseID(in.ID)
	if err != nil {
		return historyOut{}, err
	}
	if in.DeleteFiles && !in.Confirm {
		return historyOut{}, errors.New("delete_files requires confirm=true")
	}
	if in.DeleteFiles {
		for _, d := range h.svc.Store.Downloads() {
			if d.ID != id {
				continue
			}
			if d.GMAPath != "" {
				_ = os.Remove(d.GMAPath)
			}
			if d.ExtractedPath != "" {
				_ = os.RemoveAll(d.ExtractedPath)
			}
		}
	}
	if err := h.svc.Store.RemoveDownload(id); err != nil {
		return historyOut{}, err
	}
	return h.workshopHistory(context.Background(), nil, emptyIn{})
}

type confirmIn struct {
	Confirm bool `json:"confirm" jsonschema:"must be true"`
}

func (h *host) workshopHistoryClear(_ context.Context, _ *sdk.CallToolRequest, in confirmIn) (historyOut, error) {
	if !in.Confirm {
		return historyOut{}, errors.New("confirm=true is required")
	}
	if err := h.svc.Store.ClearDownloads(); err != nil {
		return historyOut{}, err
	}
	return historyOut{}, nil
}

type publishedOut struct {
	Items []store.Published `json:"items"`
	Log   []string          `json:"log,omitempty"`
}

func (h *host) workshopPublished(context.Context, *sdk.CallToolRequest, emptyIn) (publishedOut, error) {
	return publishedOut{Items: h.svc.Store.Published()}, nil
}

func (h *host) workshopPublishedRefresh(ctx context.Context, req *sdk.CallToolRequest, _ emptyIn) (publishedOut, error) {
	buf, reporter := h.reporter(ctx, req)
	if _, err := h.svc.RefreshPublished(ctx, reporter); err != nil {
		return publishedOut{Log: buf.list()}, err
	}
	return publishedOut{Items: h.svc.Store.Published(), Log: buf.list()}, nil
}

func (h *host) workshopPublishedAdd(ctx context.Context, _ *sdk.CallToolRequest, in idIn) (store.Published, error) {
	id, err := parseID(in.ID)
	if err != nil {
		return store.Published{}, err
	}
	return h.svc.AddPublished(ctx, id)
}

func (h *host) workshopForget(_ context.Context, _ *sdk.CallToolRequest, in idIn) (publishedOut, error) {
	id, err := parseID(in.ID)
	if err != nil {
		return publishedOut{}, err
	}
	if err := h.svc.Store.RemovePublished(id); err != nil {
		return publishedOut{}, err
	}
	return h.workshopPublished(context.Background(), nil, emptyIn{})
}

type uploadIn struct {
	projectInput
	Path        string `json:"path,omitempty" jsonschema:"GMA file or addon folder; folder is an alias of folder"`
	ID          string `json:"id,omitempty" jsonschema:"Workshop item to update; empty creates a new item"`
	Preview     string `json:"preview,omitempty" jsonschema:"preview image; required for new items"`
	Visibility  string `json:"visibility,omitempty" jsonschema:"public, friends, private, unlisted, or keep"`
	ChangeNote  string `json:"change_note,omitempty"`
	Title       string `json:"workshop_title,omitempty" jsonschema:"Workshop title; default addon title"`
	Description string `json:"workshop_description,omitempty"`
}

type uploadOut struct {
	ID  uint64   `json:"id"`
	URL string   `json:"url"`
	GMA string   `json:"gma"`
	Log []string `json:"log,omitempty"`
}

func (h *host) workshopUpload(ctx context.Context, req *sdk.CallToolRequest, in uploadIn) (uploadOut, error) {
	path := in.Path
	if path == "" {
		path = in.Folder
	}
	reqUp := workshop.UploadRequest{
		Title:       in.Title,
		Description: in.Description,
		PreviewPath: in.Preview,
		ChangeNote:  in.ChangeNote,
		Visibility:  workshop.VisibilityKeep,
	}
	if in.Description == "" {
		reqUp.Description = in.projectInput.Description
	}
	if in.Title == "" {
		reqUp.Title = in.projectInput.Title
	}
	var err error
	if in.ID != "" {
		if reqUp.ID, err = parseID(in.ID); err != nil {
			return uploadOut{}, err
		}
	}
	if in.Visibility != "" {
		if reqUp.Visibility, err = parseVisibility(in.Visibility); err != nil {
			return uploadOut{}, err
		}
	}

	rec, known := h.svc.Store.GetPublished(reqUp.ID)
	if reqUp.ID != 0 && known && reqUp.PreviewPath == "" {
		reqUp.PreviewPath = rec.PreviewPath
	}

	opt := core.UploadOptions{Request: reqUp}
	switch {
	case path != "":
		st, err := os.Stat(path)
		if err != nil {
			return uploadOut{}, err
		}
		if st.IsDir() {
			in.Folder = path
			p, err := h.project(in.projectInput)
			if err != nil {
				return uploadOut{}, err
			}
			opt.Project, opt.Build = p, true
			opt.Request.GMAPath = h.svc.BuildOutput(p)
		} else {
			opt.Request.GMAPath = path
		}
	case reqUp.ID != 0 && known && rec.Project != nil:
		p := *rec.Project
		opt.Project, opt.Build = &p, true
		opt.Request.GMAPath = h.svc.BuildOutput(&p)
	case reqUp.ID != 0 && known && rec.GMAPath != "":
		opt.Request.GMAPath = rec.GMAPath
	default:
		return uploadOut{}, errors.New("give a GMA file or an addon folder")
	}

	buf, reporter := h.reporter(ctx, req)
	id, err := h.svc.Upload(ctx, opt, reporter)
	if err != nil {
		return uploadOut{Log: buf.list()}, err
	}
	return uploadOut{ID: id, URL: workshop.ItemURL(id), GMA: opt.Request.GMAPath, Log: buf.list()}, nil
}

type deleteIn struct {
	ID      string `json:"id"`
	Confirm bool   `json:"confirm" jsonschema:"must be true"`
}

type deleteOut struct {
	ID  uint64   `json:"id"`
	Log []string `json:"log,omitempty"`
}

func (h *host) workshopDelete(ctx context.Context, req *sdk.CallToolRequest, in deleteIn) (deleteOut, error) {
	if !in.Confirm {
		return deleteOut{}, errors.New("confirm=true is required to delete a Workshop item")
	}
	id, err := parseID(in.ID)
	if err != nil {
		return deleteOut{}, err
	}
	buf, reporter := h.reporter(ctx, req)
	if err := h.svc.Delete(ctx, id, reporter); err != nil {
		return deleteOut{Log: buf.list()}, err
	}
	return deleteOut{ID: id, Log: buf.list()}, nil
}

func (h *host) registerGMA(server *sdk.Server) {
	addTool(h, server, "gma_info",
		"Read GMA metadata and optionally the file list.",
		h.gmaInfo)
	addTool(h, server, "gma_verify",
		"Check CRC32 checksums of every file in a GMA.",
		h.gmaVerify)
	addTool(h, server, "gma_read_file",
		"Read one file from a GMA without extracting the archive. Paths are case-insensitive.",
		h.gmaReadFile)
	addTool(h, server, "gma_scan",
		"Dry-run a GMA build: included, ignored, and disallowed files.",
		h.gmaScan)
	addTool(h, server, "gma_build",
		"Pack an addon folder into a GMA. Reads addon.json; other fields override it.",
		h.gmaBuild)
	addTool(h, server, "gma_extract",
		"Extract a GMA into a folder.",
		h.gmaExtract)
	addTool(h, server, "addon_json_read",
		"Read addon.json from an addon folder.",
		h.addonJSONRead)
	addTool(h, server, "addon_json_write",
		"Write addon.json from the given metadata and folder.",
		h.addonJSONWrite)
}

type gmaPathIn struct {
	Path  string `json:"path" jsonschema:".gma file"`
	Files *bool  `json:"files,omitempty" jsonschema:"include the file list; default true"`
	Limit int    `json:"limit,omitempty" jsonschema:"max files to return; default 500"`
}

type gmaInfoOut struct {
	Path            string    `json:"path"`
	Title           string    `json:"title"`
	Author          string    `json:"author"`
	Version         int32     `json:"version"`
	SteamID         uint64    `json:"steam_id,omitempty"`
	Timestamp       int64     `json:"timestamp,omitempty"`
	RequiredContent []string  `json:"required_content,omitempty"`
	Legacy          bool      `json:"legacy"`
	Size            int64     `json:"size"`
	FileCount       int       `json:"file_count"`
	Files           []gmaFile `json:"files,omitempty"`
	Truncated       bool      `json:"truncated,omitempty"`
}

type gmaFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

func (h *host) gmaInfo(_ context.Context, _ *sdk.CallToolRequest, in gmaPathIn) (gmaInfoOut, error) {
	inf, err := gmaops.Inspect(in.Path)
	if err != nil {
		return gmaInfoOut{}, err
	}
	out := gmaInfoOut{
		Path: inf.Path, Title: inf.Title, Author: inf.Author, Version: inf.Version,
		SteamID: inf.SteamID, Timestamp: inf.Timestamp, RequiredContent: inf.RequiredContent,
		Legacy: inf.Legacy, Size: inf.Size, FileCount: len(inf.Files),
	}
	include := in.Files == nil || *in.Files
	if !include {
		return out, nil
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 500
	}
	files := inf.Files
	if len(files) > limit {
		files = files[:limit]
		out.Truncated = true
	}
	for _, f := range files {
		out.Files = append(out.Files, gmaFile{Path: f.Path, Size: f.Size})
	}
	return out, nil
}

type verifyOut struct {
	Path     string   `json:"path"`
	Files    int      `json:"files"`
	Bad      int      `json:"bad"`
	OK       bool     `json:"ok"`
	BadFiles []string `json:"bad_files,omitempty"`
}

func (h *host) gmaVerify(ctx context.Context, req *sdk.CallToolRequest, in gmaPathIn) (verifyOut, error) {
	inf, err := gmaops.Inspect(in.Path)
	if err != nil {
		return verifyOut{}, err
	}
	_, reporter := h.reporter(ctx, req)
	res, err := gmaops.Verify(in.Path, func(done, total int) {
		if total > 0 {
			reporter.Progress(float64(done) / float64(total))
		}
	})
	if err != nil {
		return verifyOut{}, err
	}
	out := verifyOut{Path: in.Path, Files: len(res.OK), Bad: res.Bad, OK: res.Bad == 0}
	for i, ok := range res.OK {
		if !ok && i < len(inf.Files) {
			out.BadFiles = append(out.BadFiles, inf.Files[i].Path)
		}
	}
	return out, nil
}

type readFileIn struct {
	Path     string `json:"path" jsonschema:".gma file"`
	File     string `json:"file" jsonschema:"path inside the GMA, for example lua/autorun/init.lua"`
	MaxBytes int    `json:"max_bytes,omitempty"`
}

func (h *host) gmaReadFile(_ context.Context, _ *sdk.CallToolRequest, in readFileIn) (*gmaops.FileContent, error) {
	return gmaops.ReadFile(in.Path, in.File, in.MaxBytes)
}

type scanOut struct {
	Included   []gmaops.Entry `json:"included"`
	Ignored    []string       `json:"ignored,omitempty"`
	Disallowed []string       `json:"disallowed,omitempty"`
	TotalSize  int64          `json:"total_size"`
}

func (h *host) gmaScan(_ context.Context, _ *sdk.CallToolRequest, in projectInput) (scanOut, error) {
	p, err := h.project(in)
	if err != nil {
		return scanOut{}, err
	}
	res, err := gmaops.Scan(p)
	if err != nil {
		return scanOut{}, err
	}
	return scanOut{Included: res.Included, Ignored: res.Ignored, Disallowed: res.Disallowed, TotalSize: res.TotalSize}, nil
}

type buildIn struct {
	projectInput
	SaveJSON bool `json:"save_json,omitempty"`
}

type buildOut struct {
	Output  string   `json:"output"`
	Files   int      `json:"files"`
	Skipped []string `json:"skipped,omitempty"`
	Log     []string `json:"log,omitempty"`
}

func (h *host) gmaBuild(ctx context.Context, req *sdk.CallToolRequest, in buildIn) (buildOut, error) {
	p, err := h.project(in.projectInput)
	if err != nil {
		return buildOut{}, err
	}
	if in.SaveJSON {
		if err := gmaops.SaveAddonJSON(p); err != nil {
			return buildOut{}, err
		}
	}
	dest := h.svc.BuildOutput(p)
	buf, reporter := h.reporter(ctx, req)
	res, err := h.svc.Build(p, dest, reporter)
	if err != nil {
		return buildOut{Log: buf.list()}, err
	}
	return buildOut{Output: dest, Files: len(res.Included), Skipped: res.Disallowed, Log: buf.list()}, nil
}

type extractIn struct {
	Path   string `json:"path"`
	Dest   string `json:"dest,omitempty"`
	Verify *bool  `json:"verify,omitempty" jsonschema:"CRC checks; default true"`
}

type extractOut struct {
	Dest  string   `json:"dest"`
	Files int      `json:"files"`
	Log   []string `json:"log,omitempty"`
}

func (h *host) gmaExtract(ctx context.Context, req *sdk.CallToolRequest, in extractIn) (extractOut, error) {
	if in.Path == "" {
		return extractOut{}, errors.New("path is required")
	}
	dest := in.Dest
	if dest == "" {
		base := strings.TrimSuffix(filepath.Base(in.Path), filepath.Ext(in.Path))
		dest = filepath.Join(h.cfg.Uploads(), base)
	}
	verify := in.Verify == nil || *in.Verify
	buf, reporter := h.reporter(ctx, req)
	n, err := h.svc.Extract(in.Path, dest, verify, reporter)
	if err != nil {
		return extractOut{Log: buf.list()}, err
	}
	return extractOut{Dest: dest, Files: n, Log: buf.list()}, nil
}

type folderIn struct {
	Folder string `json:"folder"`
}

func (h *host) addonJSONRead(_ context.Context, _ *sdk.CallToolRequest, in folderIn) (*gmaops.Project, error) {
	if in.Folder == "" {
		return nil, errors.New("folder is required")
	}
	abs, err := filepath.Abs(in.Folder)
	if err != nil {
		return nil, err
	}
	p, err := gmaops.LoadAddonJSON(abs)
	if err != nil {
		return nil, err
	}
	p.SourceDir = abs
	return p, nil
}

func (h *host) addonJSONWrite(_ context.Context, _ *sdk.CallToolRequest, in projectInput) (*gmaops.Project, error) {
	p, err := h.project(in)
	if err != nil {
		return nil, err
	}
	if err := gmaops.SaveAddonJSON(p); err != nil {
		return nil, err
	}
	return p, nil
}

func (h *host) registerServers(server *sdk.Server) {
	addTool(h, server, "server_list",
		"List dedicated servers and whether each is installed or running. Starts gworx serverd if needed.",
		h.serverList)
	addTool(h, server, "server_get",
		"Get one dedicated server, including recent console lines.",
		h.serverGet)
	addTool(h, server, "server_create",
		"Create a dedicated server instance. Does not install files; call server_install next.",
		h.serverCreate)
	addTool(h, server, "server_update",
		"Update a dedicated server's settings. Restart the server for launch changes to apply.",
		h.serverUpdate)
	addTool(h, server, "server_install",
		"Install or update Garry's Mod dedicated server files with steamcmd.",
		h.serverInstall)
	addTool(h, server, "server_start",
		"Start a dedicated server.",
		h.serverStart)
	addTool(h, server, "server_stop",
		"Stop a dedicated server.",
		h.serverStop)
	addTool(h, server, "server_restart",
		"Restart a dedicated server.",
		h.serverRestart)
	addTool(h, server, "server_console",
		"Read recent console output from a dedicated server.",
		h.serverConsole)
	addTool(h, server, "server_send",
		"Send a console command to a running dedicated server.",
		h.serverSend)
	addTool(h, server, "server_delete",
		"Remove a dedicated server instance. Requires confirm=true. Set delete_files to also delete the install folder.",
		h.serverDelete)
}

type serverIDIn struct {
	ID    string `json:"id" jsonschema:"server id from server_list"`
	Lines int    `json:"lines,omitempty" jsonschema:"console lines to include; default 100"`
}

type serverListOut struct {
	Servers []serverd.Status `json:"servers"`
}

func (h *host) serverList(context.Context, *sdk.CallToolRequest, emptyIn) (serverListOut, error) {
	c, err := h.servers()
	if err != nil {
		return serverListOut{}, err
	}
	var servers []serverd.Status
	if err := c.CallJSON(serverd.Request{Op: "list"}, &servers); err != nil {
		return serverListOut{}, err
	}
	return serverListOut{Servers: servers}, nil
}

func (h *host) serverGet(_ context.Context, _ *sdk.CallToolRequest, in serverIDIn) (serverd.Status, error) {
	return h.serverCall(serverd.Request{Op: "get", ID: in.ID, Lines: in.Lines})
}

type serverCreateIn struct {
	Name               string `json:"name,omitempty"`
	Dir                string `json:"dir,omitempty"`
	Branch             string `json:"branch,omitempty"`
	Binary             string `json:"binary,omitempty"`
	Gamemode           string `json:"gamemode,omitempty"`
	Map                string `json:"map,omitempty"`
	MaxPlayers         int    `json:"max_players,omitempty"`
	Port               int    `json:"port,omitempty"`
	Tickrate           int    `json:"tickrate,omitempty"`
	Developer          int    `json:"developer,omitempty"`
	WorkshopCollection string `json:"workshop_collection,omitempty"`
	P2P                bool   `json:"p2p,omitempty"`
	ExtraArgs          string `json:"extra_args,omitempty"`
}

func (in serverCreateIn) instance() server.Instance {
	inst := server.NewInstance(in.Name, in.Dir)
	if in.Branch != "" {
		inst.Branch = in.Branch
	}
	if in.Binary != "" {
		inst.Binary = in.Binary
	}
	if in.Gamemode != "" {
		inst.Gamemode = in.Gamemode
	}
	if in.Map != "" {
		inst.Map = in.Map
	}
	if in.MaxPlayers > 0 {
		inst.MaxPlayers = in.MaxPlayers
	}
	if in.Port > 0 {
		inst.Port = in.Port
	}
	if in.Tickrate > 0 {
		inst.Tickrate = in.Tickrate
	}
	if in.Developer > 0 {
		inst.Developer = in.Developer
	}
	inst.WorkshopCollection = in.WorkshopCollection
	inst.P2P = in.P2P
	inst.ExtraArgs = in.ExtraArgs
	return inst
}

func (h *host) serverCreate(_ context.Context, _ *sdk.CallToolRequest, in serverCreateIn) (serverd.Status, error) {
	if in.Name == "" {
		return serverd.Status{}, errors.New("name is required")
	}
	inst := in.instance()
	c, err := h.servers()
	if err != nil {
		return serverd.Status{}, err
	}
	var st serverd.Status
	err = c.CallJSON(serverd.Request{Op: "create", Instance: &inst, Name: in.Name, Dir: in.Dir}, &st)
	return st, err
}

type serverUpdateIn struct {
	serverCreateIn
	ID string `json:"id"`
}

func (h *host) serverUpdate(_ context.Context, _ *sdk.CallToolRequest, in serverUpdateIn) (serverd.Status, error) {
	if in.ID == "" {
		return serverd.Status{}, errors.New("id is required")
	}
	cur, err := h.serverCall(serverd.Request{Op: "get", ID: in.ID})
	if err != nil {
		return serverd.Status{}, err
	}
	inst := cur.Instance
	if in.Name != "" {
		inst.Name = in.Name
	}
	if in.Dir != "" {
		inst.Dir = in.Dir
	}
	if in.Branch != "" {
		inst.Branch = in.Branch
	}
	if in.Binary != "" {
		inst.Binary = in.Binary
	}
	if in.Gamemode != "" {
		inst.Gamemode = in.Gamemode
	}
	if in.Map != "" {
		inst.Map = in.Map
	}
	if in.MaxPlayers > 0 {
		inst.MaxPlayers = in.MaxPlayers
	}
	if in.Port > 0 {
		inst.Port = in.Port
	}
	if in.Tickrate > 0 {
		inst.Tickrate = in.Tickrate
	}
	if in.Developer > 0 {
		inst.Developer = in.Developer
	}
	if in.WorkshopCollection != "" {
		inst.WorkshopCollection = in.WorkshopCollection
	}
	if in.P2P {
		inst.P2P = true
	}
	if in.ExtraArgs != "" {
		inst.ExtraArgs = in.ExtraArgs
	}
	c, err := h.servers()
	if err != nil {
		return serverd.Status{}, err
	}
	var st serverd.Status
	err = c.CallJSON(serverd.Request{Op: "update", Instance: &inst}, &st)
	return st, err
}

type serverInstallIn struct {
	ID       string `json:"id"`
	Validate bool   `json:"validate,omitempty"`
}

func (h *host) serverInstall(_ context.Context, _ *sdk.CallToolRequest, in serverInstallIn) (serverd.Status, error) {
	return h.serverCall(serverd.Request{Op: "install", ID: in.ID, Validate: in.Validate})
}

func (h *host) serverStart(_ context.Context, _ *sdk.CallToolRequest, in serverIDIn) (serverd.Status, error) {
	return h.serverCall(serverd.Request{Op: "start", ID: in.ID, Lines: in.Lines})
}

func (h *host) serverStop(_ context.Context, _ *sdk.CallToolRequest, in serverIDIn) (serverd.Status, error) {
	return h.serverCall(serverd.Request{Op: "stop", ID: in.ID, Lines: in.Lines})
}

func (h *host) serverRestart(_ context.Context, _ *sdk.CallToolRequest, in serverIDIn) (serverd.Status, error) {
	return h.serverCall(serverd.Request{Op: "restart", ID: in.ID, Lines: in.Lines})
}

func (h *host) serverConsole(_ context.Context, _ *sdk.CallToolRequest, in serverIDIn) (serverd.Status, error) {
	return h.serverCall(serverd.Request{Op: "console", ID: in.ID, Lines: in.Lines})
}

type serverSendIn struct {
	ID      string `json:"id"`
	Command string `json:"command"`
	Lines   int    `json:"lines,omitempty"`
}

func (h *host) serverSend(_ context.Context, _ *sdk.CallToolRequest, in serverSendIn) (serverd.Status, error) {
	return h.serverCall(serverd.Request{Op: "send", ID: in.ID, Command: in.Command, Lines: in.Lines})
}

type serverDeleteIn struct {
	ID          string `json:"id"`
	DeleteFiles bool   `json:"delete_files,omitempty"`
	Confirm     bool   `json:"confirm"`
}

func (h *host) serverDelete(_ context.Context, _ *sdk.CallToolRequest, in serverDeleteIn) (map[string]any, error) {
	if !in.Confirm {
		return nil, errors.New("confirm=true is required")
	}
	c, err := h.servers()
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = c.CallJSON(serverd.Request{Op: "delete", ID: in.ID, Files: in.DeleteFiles}, &out)
	return out, err
}

func (h *host) serverCall(req serverd.Request) (serverd.Status, error) {
	if req.ID == "" {
		return serverd.Status{}, errors.New("id is required")
	}
	c, err := h.servers()
	if err != nil {
		return serverd.Status{}, err
	}
	var st serverd.Status
	err = c.CallJSON(req, &st)
	return st, err
}
