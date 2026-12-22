package workshop

// Garry's Mod shows the "generic" rich presence value as-is. Friends list
// examples from the game itself are complete phrases such as "In Menus" and
// "Joining a server".
const (
	presenceIdle     = "In GWorX"
	presenceDownload = "Downloading a Workshop addon"
	presenceUpload   = "Uploading a Workshop addon"
	presenceUpdate   = "Updating a Workshop addon"
	presenceDelete   = "Deleting a Workshop addon"
	presenceList     = "Checking published addons"
	presencePreviews = "Loading Workshop previews"
)

func (s *Steamworks) setPresence(text string) {
	s.mu.Lock()
	s.presence = text
	s.mu.Unlock()
}

// applyPresence publishes the current Workshop activity under Garry's Mod.
// Steam only keeps this while the helper process is connected.
func (s *Steamworks) applyPresence(a *steamAPI) {
	if a == nil || a.friends == 0 || a.setRichPresence == nil {
		return
	}
	s.mu.Lock()
	text := s.presence
	s.mu.Unlock()
	if text == "" {
		text = presenceIdle
	}
	a.setRichPresence(a.friends, "steam_display", "#Status_Generic")
	a.setRichPresence(a.friends, "generic", text)
}
