// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// Package config loads user configuration for vellum from a YAML file.
//
// Path resolves config.yaml in the per-user configuration directory.
// A missing file is not an error; Load returns an empty Config.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/marcelocantos/vellum/convert"
	"github.com/marcelocantos/vellum/internal/xdg"
)

// Config is the on-disk vellum configuration.
type Config struct {
	// Backend names the default renderer ("weasyprint" or "prince"). Empty
	// resolves to convert.DefaultBackend (WeasyPrint).
	Backend string `yaml:"backend,omitempty"`
	// Template names the default PowerPoint reference deck for pptx
	// output. It takes a .pptx or .potx path, a bare name in the config
	// directory's templates folder, or empty for pandoc's default deck.
	Template string `yaml:"template,omitempty"`
	// Style holds default style overrides applied to every conversion.
	Style *convert.Style `yaml:"style,omitempty"`
	// Viewer configures the view server (vellum serve-view).
	Viewer *Viewer `yaml:"viewer,omitempty"`
}

// Viewer is the view server's part of the configuration.
type Viewer struct {
	// Folders are served from the start, with everything beneath them, so
	// no document in them needs opening first. Each is an absolute path;
	// a leading "~" is the home folder. "/" serves everything. Without
	// this the server serves only folders a document was opened from.
	Folders []string `yaml:"folders,omitempty"`
	// Remote turns on the read-only remote reader (see viewer.RemoteReader).
	Remote *Remote `yaml:"remote,omitempty"`
}

// Remote is the remote reader's configuration. It is on only when URL and
// at least one folder are set.
type Remote struct {
	// URL is where a proxy the user runs (tailscale serve) publishes the
	// reader, such as https://mac.tailnet.ts.net:18749.
	URL string `yaml:"url,omitempty"`
	// Addr is the loopback address the reader listens on.
	Addr string `yaml:"addr,omitempty"`
	// Folders are the only folders it serves; "~" is the home folder.
	Folders []string `yaml:"folders,omitempty"`
	// TaskWriteback lets the reader tick a checklist item in the Markdown
	// file itself (viewer.RemoteReader.TaskWriteback). Off, the default:
	// ticks stay in the reader's browser and the file is never written.
	TaskWriteback bool `yaml:"task_writeback,omitempty"`
}

// homePrefix is how a configured path names the home folder.
const homePrefix = "~"

// ViewerFolders returns Viewer.Folders as absolute, cleaned paths. A
// folder that is not absolute once "~" is expanded is an error. Whether
// a folder exists is left to the server: a config file shared between
// machines may name folders only one of them has.
func (c *Config) ViewerFolders() ([]string, error) {
	if c.Viewer == nil {
		return nil, nil
	}
	return absFolders("viewer.folders", c.Viewer.Folders)
}

// RemoteFolders returns Viewer.Remote.Folders like ViewerFolders.
func (c *Config) RemoteFolders() ([]string, error) {
	if c.Viewer == nil || c.Viewer.Remote == nil {
		return nil, nil
	}
	return absFolders("viewer.remote.folders", c.Viewer.Remote.Folders)
}

func absFolders(key string, folders []string) ([]string, error) {
	var out []string
	for _, f := range folders {
		p := strings.TrimSpace(f)
		rest, tilde := strings.CutPrefix(p, homePrefix)
		if tilde && (rest == "" || rest[0] == '/' || rest[0] == filepath.Separator) {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, fmt.Errorf("%s: %q: %w", key, f, err)
			}
			p = filepath.Join(home, rest)
		}
		if !filepath.IsAbs(p) {
			return nil, fmt.Errorf("%s: %q is not an absolute path", key, f)
		}
		out = append(out, filepath.Clean(p))
	}
	return out, nil
}

// Path returns config.yaml under $XDG_CONFIG_HOME/vellum when set,
// otherwise under %APPDATA%\vellum when available on Windows, with
// ~/.config/vellum as the fallback.
func Path() (string, error) {
	dir, err := xdg.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.yaml"), nil
}

// Load reads and parses the config file. A missing file is not an error:
// Load returns &Config{} in that case.
func Load() (*Config, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return &Config{}, nil
		}
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return &cfg, nil
}
