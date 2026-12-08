package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// Config is the user settings file.
type Config struct {
	ColumnWidth    int  `toml:"column_width"`
	Typewriter     bool `toml:"typewriter"`
	FocusMode      bool `toml:"focus_mode"`
	EmDash         bool `toml:"em_dash"`
	StatusBar      bool `toml:"status_bar"`
	Terminators    bool `toml:"terminators"`
	AutosaveIdleMS int  `toml:"autosave_idle_ms"`
}

// DefaultConfig returns the settings used when no config file exists.
func DefaultConfig() Config {
	return Config{ColumnWidth: 72, EmDash: true, StatusBar: true, AutosaveIdleMS: 2000}
}

func (c *Config) clamp() {
	c.ColumnWidth = min(max(c.ColumnWidth, 40), 120)
	c.AutosaveIdleMS = min(max(c.AutosaveIdleMS, 200), 60000)
}

func xdgPath(env, fallback, name string) (string, error) {
	base := os.Getenv(env)
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, fallback)
	}
	return filepath.Join(base, "atwood", name), nil
}

func configPath() (string, error) { return xdgPath("XDG_CONFIG_HOME", ".config", "config.toml") }

func statePath() (string, error) {
	return xdgPath("XDG_STATE_HOME", filepath.Join(".local", "state"), "state.json")
}

// LoadConfig reads the config file. A missing file yields defaults; unknown
// keys are ignored and out-of-range values clamped. On a parse error the
// defaults are returned with the error.
func LoadConfig() (Config, error) {
	c := DefaultConfig()
	p, err := configPath()
	if err != nil {
		return c, err
	}
	if _, err := toml.DecodeFile(p, &c); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return DefaultConfig(), nil
		}
		return DefaultConfig(), err
	}
	c.clamp()
	return c, nil
}

// SaveConfig writes c atomically, creating the config directory.
func SaveConfig(c Config) error {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(c); err != nil {
		return err
	}
	p, err := configPath()
	if err != nil {
		return err
	}
	return writeCreatingDir(p, buf.Bytes())
}

func writeCreatingDir(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return WriteFile(p, data)
}

// Pos is a cursor position: paragraph index and byte offset.
type Pos struct {
	Para int `json:"para"`
	Off  int `json:"off"`
}

// State is the session state. LastFile maps an absolute folder path to the
// base name of its last open file; Cursor maps an absolute file path to its
// last cursor position.
type State struct {
	LastFile map[string]string `json:"last_file"`
	Cursor   map[string]Pos    `json:"cursor"`
}

// LoadState reads the state file. A missing file yields an empty state; a
// corrupt one yields an empty state and the error.
func LoadState() (*State, error) {
	st := &State{}
	p, err := statePath()
	if err == nil {
		var data []byte
		if data, err = os.ReadFile(p); err == nil {
			if err = json.Unmarshal(data, st); err != nil {
				st = &State{}
			}
		} else if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	}
	if st.LastFile == nil {
		st.LastFile = map[string]string{}
	}
	if st.Cursor == nil {
		st.Cursor = map[string]Pos{}
	}
	return st, err
}

// Save writes the state atomically, creating the state directory.
func (s *State) Save() error {
	data, err := json.MarshalIndent(s, "", "\t")
	if err != nil {
		return err
	}
	p, err := statePath()
	if err != nil {
		return err
	}
	return writeCreatingDir(p, append(data, '\n'))
}
