package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/Pika-Software/gworx/internal/config"
	"github.com/Pika-Software/gworx/internal/core"
	"github.com/Pika-Software/gworx/internal/server"
	"github.com/Pika-Software/gworx/internal/serverd"
)

// serverPage is the Dedicated Server tab: an instance picker and the page of
// the selected instance.
type serverPage struct {
	a *App

	picker    *widget.Select
	body      *fyne.Container
	view      *instanceView
	history   *consoleHistoryStore
	message   *widget.Label
	servers   []serverd.Status
	preferred string

	watchCtx context.Context
	cancel   context.CancelFunc
	reading  bool
}

func newServerPage(a *App) *serverPage {
	p := &serverPage{a: a, body: container.NewStack(), message: wrapLabel("Loading dedicated servers…")}
	p.history = loadConsoleHistory(filepath.Join(config.Dir(), "console-history.json"))
	p.picker = widget.NewSelect(nil, func(string) { p.showSelected() })
	p.picker.PlaceHolder = "Select server"
	return p
}

func (p *serverPage) watch() {
	if p.watchCtx != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.watchCtx, p.cancel = ctx, cancel
	p.refresh()
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				fyne.Do(func() {
					if ctx.Err() == nil {
						p.refresh()
					}
				})
			}
		}
	}()
}

func (p *serverPage) unwatch() {
	if p.cancel != nil {
		p.cancel()
	}
	p.watchCtx, p.cancel, p.reading = nil, nil, false
}

func (p *serverPage) refresh() {
	ctx := p.watchCtx
	if ctx == nil || p.reading {
		return
	}
	id := p.preferred
	if id == "" && p.view != nil {
		id = p.view.id
	}
	p.reading = true
	go func() {
		query, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		servers, selected, err := readServers(query, id)
		if ctx.Err() != nil {
			return
		}
		fyne.Do(func() {
			if ctx.Err() != nil {
				return
			}
			p.reading = false
			if err != nil {
				p.message.SetText("Could not read dedicated servers. " + err.Error())
				p.message.Show()
				return
			}
			p.apply(servers, selected)
		})
	}()
}

func readServers(ctx context.Context, id string) ([]serverd.Status, *serverd.Status, error) {
	client, err := serverd.ConnectOrStartContext(ctx)
	if err != nil {
		return nil, nil, err
	}
	var servers []serverd.Status
	if err := client.CallJSONContext(ctx, serverd.Request{Op: "list"}, &servers); err != nil {
		return nil, nil, err
	}
	if len(servers) == 0 {
		return servers, nil, nil
	}
	if !slices.ContainsFunc(servers, func(st serverd.Status) bool { return st.ID == id }) {
		id = servers[0].ID
	}
	var selected serverd.Status
	if err := client.CallJSONContext(ctx, serverd.Request{Op: "get", ID: id, Lines: maxLogLines}, &selected); err != nil {
		// The selection may have been deleted by another client since list.
		return servers, nil, nil
	}
	return servers, &selected, nil
}

func (p *serverPage) apply(servers []serverd.Status, selected *serverd.Status) {
	p.message.Hide()
	id := p.preferred
	if id == "" && p.view != nil {
		id = p.view.id
	}
	p.servers = servers
	names := make([]string, len(servers))
	index := -1
	for i, st := range servers {
		names[i] = st.Name
		if st.ID == id {
			index = i
			p.preferred = ""
		}
	}
	if index < 0 && len(servers) > 0 {
		index = 0
	}

	pickerChanged := !slices.Equal(names, p.picker.Options) || index != p.picker.SelectedIndex()
	if pickerChanged {
		p.picker.SetOptions(names)
	}
	if index >= 0 {
		if pickerChanged {
			p.picker.SetSelectedIndex(index)
		}
		p.showSelected()
		if selected != nil && selected.ID == p.view.id {
			p.view.apply(*selected)
		}
		return
	}
	if pickerChanged {
		p.picker.ClearSelected()
	}
	if p.view != nil || len(p.body.Objects) == 0 {
		p.showSelected()
	}
}

func (p *serverPage) showSelected() {
	i := p.picker.SelectedIndex()
	if i < 0 || i >= len(p.servers) {
		p.detachView()
		p.body.Objects = []fyne.CanvasObject{container.NewCenter(container.NewVBox(
			widget.NewLabelWithStyle("No dedicated servers yet", fyne.TextAlignCenter, fyne.TextStyle{Bold: true}),
			widget.NewLabelWithStyle("Create one; GWorX installs it with steamcmd.", fyne.TextAlignCenter, fyne.TextStyle{}),
			container.NewCenter(widget.NewButtonWithIcon("New server…", theme.ContentAddIcon(), p.create)),
		))}
		p.body.Refresh()
		return
	}

	st := p.servers[i]
	if p.view != nil && p.view.id == st.ID {
		p.view.updateStatus(st)
		return
	}
	p.detachView()
	p.view = newInstanceView(p, st.Instance)
	p.view.apply(st)
	p.body.Objects = []fyne.CanvasObject{p.view.object()}
	p.body.Refresh()
}

func (p *serverPage) detachView() {
	if p.view != nil {
		p.view.input.dismissSuggest()
		p.view.inf.Stop()
		p.view = nil
	}
}

func (p *serverPage) run(call func(*serverd.Client) error, done func()) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		client, err := serverd.ConnectOrStartContext(ctx)
		if err == nil {
			err = call(client)
		}
		fyne.Do(func() {
			if err != nil {
				if err.Error() != context.Canceled.Error() {
					p.a.showError(err)
				}
			} else if done != nil {
				done()
			}
			p.refresh()
		})
	}()
}

// create asks for a name, location and branch, then offers to install.
func (p *serverPage) create() {
	cfg := p.a.cfg

	defaultDir := func(n string) string {
		if strings.TrimSpace(n) == "" {
			return filepath.Join(cfg.Servers(), "server")
		}
		return filepath.Join(cfg.Servers(), core.Slug(n))
	}

	name := widget.NewEntry()
	name.SetPlaceHolder("My Server")
	dir := widget.NewEntry()
	dir.SetText(defaultDir(""))
	dirEdited := false
	name.OnChanged = func(s string) {
		if !dirEdited {
			dir.SetText(defaultDir(s))
		}
	}
	dir.OnChanged = func(s string) {
		if s != defaultDir(name.Text) {
			dirEdited = true
		}
	}

	branch := widget.NewSelectEntry(server.Branches)
	branch.SetText("public")

	items := []*widget.FormItem{
		widget.NewFormItem("Name", name),
		{Text: "Location", Widget: p.a.pathEntry(dir, true, nil, func(string) { dirEdited = true }),
			HintText: "An empty folder for a new install, or an existing server folder"},
		widget.NewFormItem("Branch", branch),
	}

	d := dialog.NewForm("New dedicated server", "Create", "Cancel", items, func(ok bool) {
		if !ok {
			return
		}
		in := server.NewInstance(strings.TrimSpace(name.Text), strings.TrimSpace(dir.Text))
		in.Branch = strings.TrimSpace(branch.Text)
		var created serverd.Status
		p.run(func(client *serverd.Client) error {
			return client.CallJSON(serverd.Request{Op: "create", Instance: &in}, &created)
		}, func() {
			p.preferred = created.ID
			if created.Installed {
				dialog.ShowInformation("Server added", "Found an existing server in "+created.Dir+". Press Start to run it, or Install / Update to update it.", p.a.win)
				return
			}
			dialog.ShowConfirm("Install server", fmt.Sprintf("Download Garry's Mod Dedicated Server (%s branch, a few GB) into\n%s now?", created.Branch, created.Dir), func(ok bool) {
				if ok {
					p.run(func(client *serverd.Client) error {
						return client.CallJSON(serverd.Request{Op: "install", ID: created.ID}, nil)
					}, nil)
				}
			}, p.a.win)
		})
	}, p.a.win)
	d.Resize(fyne.NewSize(560, 0))
	d.Show()
	p.a.win.Canvas().Focus(name)
}

func (p *serverPage) object() fyne.CanvasObject {
	newBtn := widget.NewButtonWithIcon("New server…", theme.ContentAddIcon(), p.create)
	top := container.NewBorder(nil, nil, widget.NewLabel("Server"), newBtn, p.picker)

	return container.NewBorder(container.NewVBox(top, widget.NewSeparator(), p.message), nil, nil, nil, p.body)
}

// instanceView is the page of one server instance.
type instanceView struct {
	p      *serverPage
	id     string
	stored server.Instance
	state  string
	lines  []string

	status   *widget.Label
	progress *widget.ProgressBar
	inf      *widget.ProgressBarInfinite

	startBtn, stopBtn, restartBtn, installBtn, deleteBtn *widget.Button
	sendBtn                                              *widget.Button
	validate                                             *widget.Check

	name, dir, workshop, extra      *widget.Entry
	branch, gamemode, level, binary *widget.SelectEntry
	maxPlayers, port, tickrate      *widget.Entry
	developer                       *widget.Select
	p2p                             *widget.Check
	command                         *widget.Label
	tokenNote                       *widget.Label
	saveBtn                         *widget.Button

	console *logView
	suggest *suggestList
	input   *consoleEntry
	learned *consoleNames
}

func newInstanceView(p *serverPage, in server.Instance) *instanceView {
	v := &instanceView{p: p, id: in.ID, stored: in}

	v.status = widget.NewLabel("")
	v.status.TextStyle.Bold = true
	v.progress = widget.NewProgressBar()
	v.progress.TextFormatter = func() string { return "" }
	v.progress.Hide()
	v.inf = widget.NewProgressBarInfinite()
	v.inf.Hide()
	v.inf.Stop()

	v.startBtn = widget.NewButtonWithIcon("Start", theme.MediaPlayIcon(), v.start)
	v.startBtn.Importance = widget.HighImportance
	v.stopBtn = widget.NewButtonWithIcon("Stop", theme.MediaStopIcon(), v.stop)
	v.restartBtn = widget.NewButtonWithIcon("Restart", theme.MediaReplayIcon(), v.restart)
	v.installBtn = widget.NewButtonWithIcon("Install / Update", theme.DownloadIcon(), func() { v.install(v.validate.Checked) })
	v.validate = widget.NewCheck("Validate files", nil)
	v.deleteBtn = widget.NewButtonWithIcon("", theme.DeleteIcon(), v.remove)

	// configuration form
	v.name = widget.NewEntry()
	v.dir = widget.NewEntry()
	v.branch = widget.NewSelectEntry(server.Branches)
	v.binary = widget.NewSelectEntry(server.Entrypoints())
	v.binary.SetPlaceHolder("auto")
	v.gamemode = widget.NewSelectEntry(server.Gamemodes)
	v.level = widget.NewSelectEntry(server.Maps)
	v.maxPlayers = numberEntry()
	v.port = numberEntry()
	v.tickrate = numberEntry()
	v.developer = widget.NewSelect([]string{"0", "1", "2"}, nil)
	v.workshop = widget.NewEntry()
	v.workshop.SetPlaceHolder("Collection ID or Workshop link")
	v.p2p = widget.NewCheck("Enable P2P (-p2p)", nil)
	v.extra = widget.NewEntry()
	v.extra.SetPlaceHolder("+hostname \"My Server\" +sv_password secret")
	v.command = widget.NewLabel("")
	v.command.TextStyle.Monospace = true
	v.command.Wrapping = fyne.TextWrapBreak
	v.command.Selectable = true
	v.tokenNote = widget.NewLabel("")
	v.tokenNote.Wrapping = fyne.TextWrapWord
	v.tokenNote.Importance = widget.LowImportance
	v.saveBtn = widget.NewButtonWithIcon("Save", theme.DocumentSaveIcon(), func() { v.save() })

	v.load(in)
	for _, e := range []*widget.Entry{v.name, v.maxPlayers, v.port, v.tickrate, v.workshop, v.extra} {
		e.OnChanged = func(string) { v.preview() }
	}
	v.dir.OnChanged = func(string) {
		v.refreshEntrypoints()
		v.preview()
	}
	for _, e := range []*widget.SelectEntry{v.branch, v.binary, v.gamemode, v.level} {
		e.OnChanged = func(string) { v.preview() }
	}
	v.developer.OnChanged = func(string) { v.preview() }
	v.p2p.OnChanged = func(bool) { v.preview() }

	// console
	v.learned = &consoleNames{}
	v.console = newLogViewWith(false)
	v.suggest = newSuggestList(v.pickSuggest)
	v.input = newConsoleEntry(v.commandNames)
	v.input.suggest = v.suggest
	if p.history != nil {
		v.input.hist.items = p.history.list(in.ID)
	}
	v.input.SetPlaceHolder("Command (Up/Down history, Tab completes)")
	v.input.OnSubmitted = func(string) { v.send() }
	v.sendBtn = widget.NewButtonWithIcon("Send", theme.MailSendIcon(), v.send)

	return v
}

func numberEntry() *widget.Entry {
	e := widget.NewEntry()
	e.Validator = func(s string) error {
		if _, err := strconv.Atoi(strings.TrimSpace(s)); err != nil {
			return errors.New("must be a number")
		}
		return nil
	}
	return e
}

func (v *instanceView) apply(st serverd.Status) {
	v.updateStatus(st)
	if slices.Equal(v.lines, st.Console) {
		return
	}
	if len(v.lines) <= len(st.Console) && slices.Equal(v.lines, st.Console[:len(v.lines)]) {
		for _, line := range st.Console[len(v.lines):] {
			v.noteConsole(line)
			v.console.add(line)
		}
	} else {
		for _, line := range st.Console {
			v.noteConsole(line)
		}
		v.console.setLines(st.Console)
	}
	v.lines = st.Console
}

func (v *instanceView) updateStatus(st serverd.Status) {
	if st.Instance != v.stored {
		clean := v.instance() == v.stored
		v.stored = st.Instance
		if clean {
			v.load(v.stored)
		}
	}
	if v.state != st.State {
		v.setState(st.State)
	}
	if st.State == server.Installing.String() {
		if st.Progress == nil || *st.Progress < 0 {
			if !v.inf.Visible() {
				v.progress.Hide()
				v.inf.Show()
				v.inf.Start()
			}
		} else {
			v.inf.Stop()
			v.inf.Hide()
			v.progress.SetValue(min(*st.Progress, 1))
			v.progress.Show()
		}
	}
}

func (v *instanceView) noteConsole(line string) {
	if v.learned == nil {
		return
	}
	v.learned.add(parseCvarLine(stripANSI(line)))
}

func (v *instanceView) commandNames() []string {
	if v.learned == nil {
		return nil
	}
	return v.learned.list()
}

func (v *instanceView) pickSuggest(text string) {
	v.input.picking = true
	v.input.applyPicked(text)
	fyne.Do(func() {
		v.input.picking = false
		if v.p != nil && v.p.a != nil && v.p.a.win != nil {
			v.p.a.win.Canvas().Focus(v.input)
		}
	})
}

func (v *instanceView) load(in server.Instance) {
	v.name.SetText(in.Name)
	v.dir.SetText(in.Dir)
	v.branch.SetText(in.Branch)
	v.binary.SetText(in.Binary)
	v.gamemode.SetText(in.Gamemode)
	v.level.SetText(in.Map)
	v.maxPlayers.SetText(strconv.Itoa(in.MaxPlayers))
	v.port.SetText(strconv.Itoa(in.Port))
	v.tickrate.SetText(strconv.Itoa(in.Tickrate))
	v.developer.SetSelected(strconv.Itoa(in.Developer))
	v.workshop.SetText(in.WorkshopCollection)
	v.p2p.SetChecked(in.P2P)
	v.extra.SetText(in.ExtraArgs)
	v.refreshEntrypoints()
	v.preview()
}

// refreshEntrypoints lists only entrypoints that exist in the server folder.
func (v *instanceView) refreshEntrypoints() {
	if v.binary == nil {
		return
	}
	v.binary.SetOptions(server.PresentEntrypoints(strings.TrimSpace(v.dir.Text)))
}

// instance reads the form. Numbers that don't parse are left as 0 (caught by Validate).
func (v *instanceView) instance() server.Instance {
	in := v.stored
	atoi := func(e *widget.Entry) int {
		n, _ := strconv.Atoi(strings.TrimSpace(e.Text))
		return n
	}
	in.Name = strings.TrimSpace(v.name.Text)
	in.Dir = strings.TrimSpace(v.dir.Text)
	in.Branch = strings.TrimSpace(v.branch.Text)
	in.Binary = strings.TrimSpace(v.binary.Text)
	in.Gamemode = strings.TrimSpace(v.gamemode.Text)
	in.Map = strings.TrimSpace(v.level.Text)
	in.MaxPlayers = atoi(v.maxPlayers)
	in.Port = atoi(v.port)
	in.Tickrate = atoi(v.tickrate)
	in.Developer, _ = strconv.Atoi(v.developer.Selected)
	in.WorkshopCollection = strings.TrimSpace(v.workshop.Text)
	in.P2P = v.p2p.Checked
	in.ExtraArgs = v.extra.Text
	return in
}

// preview shows the startup command for the current form values.
func (v *instanceView) preview() {
	if v.command == nil {
		return
	}
	cfg := v.p.a.cfg
	in := v.instance()
	if err := in.Validate(); err != nil {
		v.command.SetText("⚠ " + err.Error())
	} else {
		v.command.SetText(in.CommandLine(cfg.SteamAccountToken, cfg.ServerWrapper))
	}
	if cfg.SteamAccountToken == "" {
		v.tokenNote.SetText("Servers without a Steam Account Token rank lower in the public server browser.")
	} else {
		v.tokenNote.SetText("The Steam Account Token from Settings is added as +sv_setsteamaccount.")
	}
}

func (v *instanceView) save() {
	in := v.instance()
	v.p.run(func(client *serverd.Client) error {
		return client.CallJSON(serverd.Request{Op: "update", Instance: &in}, nil)
	}, nil)
}

func (v *instanceView) setState(st string) {
	v.state = st
	v.status.SetText(st)
	switch st {
	case server.Running.String():
		v.status.Importance = widget.SuccessImportance
	case server.Installing.String(), server.Starting.String(), server.Stopping.String():
		v.status.Importance = widget.WarningImportance
	default:
		v.status.Importance = widget.MediumImportance
	}
	v.status.Refresh()

	enable := func(b *widget.Button, on bool) {
		if on {
			b.Enable()
		} else {
			b.Disable()
		}
	}
	stopped := st == server.Stopped.String()
	running := st == server.Running.String()
	installing := st == server.Installing.String()
	enable(v.startBtn, stopped)
	enable(v.installBtn, stopped)
	enable(v.deleteBtn, stopped)
	enable(v.stopBtn, running || installing)
	enable(v.restartBtn, running)
	enable(v.sendBtn, running)
	if installing {
		v.stopBtn.SetText("Cancel")
	} else {
		v.stopBtn.SetText("Stop")
		v.progress.Hide()
		v.inf.Stop()
		v.inf.Hide()
	}
}

func (v *instanceView) runWithSettings(op string, validate bool) {
	in, stored := v.instance(), v.stored
	v.p.run(func(client *serverd.Client) error {
		if in != stored {
			if err := client.CallJSON(serverd.Request{Op: "update", Instance: &in}, nil); err != nil {
				return err
			}
		}
		return client.CallJSON(serverd.Request{Op: op, ID: v.id, Validate: validate}, nil)
	}, nil)
}

func (v *instanceView) start() {
	v.runWithSettings("start", false)
}

func (v *instanceView) stop() {
	v.p.run(func(client *serverd.Client) error {
		return client.CallJSON(serverd.Request{Op: "stop", ID: v.id}, nil)
	}, nil)
}

func (v *instanceView) restart() {
	v.runWithSettings("restart", false)
}

func (v *instanceView) install(validate bool) {
	v.runWithSettings("install", validate)
}

func (v *instanceView) send() {
	cmd := strings.TrimSpace(v.input.Text)
	if cmd == "" || v.state != server.Running.String() {
		return
	}
	v.p.run(func(client *serverd.Client) error {
		return client.CallJSON(serverd.Request{Op: "send", ID: v.id, Command: cmd}, nil)
	}, func() {
		v.input.hist.push(cmd)
		if v.p.history != nil {
			v.p.history.put(v.id, v.input.hist.items)
		}
		if strings.TrimSpace(v.input.Text) == cmd {
			v.input.SetText("")
		}
	})
}

func (v *instanceView) openFolder() {
	dir := strings.TrimSpace(v.dir.Text)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		v.p.a.showError(err)
		return
	}
	v.p.a.openPath(dir)
}

func (v *instanceView) remove() {
	in := v.stored
	files := widget.NewCheck("Also delete the server files in "+in.Dir, nil)
	dialog.ShowCustomConfirm("Delete server", "Delete", "Cancel",
		container.NewVBox(widget.NewLabel(fmt.Sprintf("Remove %q from GWorX?", in.Name)), files),
		func(ok bool) {
			if !ok {
				return
			}
			req := serverd.Request{Op: "delete", ID: v.id, Files: files.Checked}
			v.p.run(func(client *serverd.Client) error {
				return client.CallJSON(req, nil)
			}, nil)
		}, v.p.a.win)
}

func (v *instanceView) object() fyne.CanvasObject {
	toolbar := container.NewHBox(
		v.startBtn, v.stopBtn, v.restartBtn,
		widget.NewSeparator(),
		v.installBtn, v.validate,
		widget.NewSeparator(),
		widget.NewButtonWithIcon("Open folder", theme.FolderOpenIcon(), v.openFolder),
	)
	header := container.NewBorder(nil, container.NewStack(v.progress, v.inf), nil,
		container.NewHBox(v.status, v.deleteBtn), container.NewHScroll(toolbar))

	entrypointHint := "Empty uses the first one that is installed"
	if names := server.Entrypoints(); len(names) > 0 {
		entrypointHint = strings.Join(names, " or ") + ". " + entrypointHint
	}
	form := widget.NewForm(
		widget.NewFormItem("Name", v.name),
		widget.NewFormItem("Location", v.p.a.pathEntry(v.dir, true, nil, nil)),
		widget.NewFormItem("Branch", withHint(v.branch, "Install / Update after changing it")),
		widget.NewFormItem("Entrypoint", withHint(v.binary, entrypointHint)),
		widget.NewFormItem("Gamemode", v.gamemode),
		widget.NewFormItem("Level", v.level),
		widget.NewFormItem("Max players", v.maxPlayers),
		widget.NewFormItem("Port", v.port),
		widget.NewFormItem("Tickrate", v.tickrate),
		widget.NewFormItem("developer", withHint(v.developer, "0 = off, 1/2 = more console output")),
		widget.NewFormItem("Workshop", withHint(v.workshop, "+host_workshop_collection — empty to skip")),
		widget.NewFormItem("P2P", v.p2p),
		widget.NewFormItem("Extra args", withHint(v.extra, "Added to the command line as-is")),
	)

	settings := container.NewVBox(
		form,
		container.NewHBox(v.saveBtn),
		widget.NewLabelWithStyle("Startup command", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		v.command,
		v.tokenNote,
	)

	clearBtn := widget.NewButtonWithIcon("", theme.ContentClearIcon(), func() {
		v.p.run(func(client *serverd.Client) error {
			return client.CallJSON(serverd.Request{Op: "clear_console", ID: v.id}, nil)
		}, nil)
	})
	inputRow := container.NewBorder(nil, nil, nil, container.NewHBox(v.sendBtn, clearBtn), v.input)
	gap := theme.InnerPadding()
	bottom := container.New(insetLayout{gap, 0, gap, 0}, container.NewVBox(v.suggest, inputRow))
	console := container.NewBorder(
		widget.NewLabelWithStyle("Console", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		bottom,
		nil, nil, v.console.panel(),
	)

	split := container.NewHSplit(container.NewVScroll(inset(settings)), insetSides(console))
	split.Offset = 0.42

	return container.NewBorder(header, nil, nil, nil, split)
}
