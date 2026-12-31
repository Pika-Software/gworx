package core

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/Pika-Software/gworx/internal/config"
)

var secretKeys = map[string]bool{"web_api_key": true, "steam_account_token": true}

func ConfigMap(cfg *config.Config, mask bool) (map[string]any, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if mask {
		for k := range secretKeys {
			if s, _ := m[k].(string); s != "" {
				m[k] = "********"
			}
		}
	}
	return m, nil
}

func SetConfigKey(cfg *config.Config, key, value string) error {
	m, err := ConfigMap(cfg, false)
	if err != nil {
		return err
	}
	old, ok := m[key]
	if !ok {
		return fmt.Errorf("unknown key %q", key)
	}
	switch old.(type) {
	case bool:
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("%s expects true or false", key)
		}
		m[key] = b
	case []any, nil:
		if _, isList := old.([]any); isList || key == "default_ignore" {
			m[key] = splitList(value)
		} else {
			m[key] = value
		}
	default:
		m[key] = value
	}
	if key == "backend" && value != string(config.BackendSteamCMD) && value != string(config.BackendSteamworks) {
		return fmt.Errorf("backend must be %s or %s", config.BackendSteamCMD, config.BackendSteamworks)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, cfg); err != nil {
		return err
	}
	return cfg.Save()
}
