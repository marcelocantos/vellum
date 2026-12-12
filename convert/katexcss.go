// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/marcelocantos/vellum/embed"
	"github.com/marcelocantos/vellum/internal/fileurl"
)

// katexHead returns the <head> snippet that styles KaTeX output. The
// stylesheet is never fetched from the network: href names where the
// consumer finds vellum's own copy. The view server passes its
// /_vellum/katex/ route; every other sink links the copy that
// KaTeXAssetDir lays out under the user cache directory, which
// WeasyPrint, Prince and a browser opening the file all read as file://.
func katexHead(href string) (string, error) {
	if href == "" {
		dir, err := KaTeXAssetDir()
		if err != nil {
			return "", err
		}
		href = fileurl.FromPath(filepath.Join(dir, embed.KaTeXCSSName))
	}
	return `<link rel="stylesheet" href="` + href + `">`, nil
}

// katexInlineHead returns KaTeX's stylesheet as a <style> element whose
// fonts are data: URLs, for a page handed to an engine that fetches
// nothing (Options.KaTeXInline). It reads only the embedded copy.
var katexInlineHead = sync.OnceValues(func() (string, error) {
	tree := embed.KaTeX()
	css, err := fs.ReadFile(tree, embed.KaTeXCSSName)
	if err != nil {
		return "", fmt.Errorf("katex stylesheet: %w", err)
	}
	var missing error
	inlined := rewriteCSSURLs(string(css), func(ref string) refDecision {
		name := path.Clean(path.Join(path.Dir(embed.KaTeXCSSName), ref))
		b, err := fs.ReadFile(tree, name)
		if err != nil {
			missing = fmt.Errorf("katex font %s: %w", ref, err)
			return refDecision{kind: refDrop}
		}
		return refDecision{kind: refReplace, repl: dataURL(mediaTypeFor(name, b), b)}
	})
	if missing != nil {
		return "", missing
	}
	return "<style>\n" + inlined + "\n</style>", nil
})

var katexAssetDir = sync.OnceValues(materialiseKaTeX)

// KaTeXAssetDir returns the directory holding vellum's copy of the KaTeX
// stylesheet and fonts, under os.UserCacheDir (vellum/katex/<version>).
// Each embedded bundle gets its own directory. Publishing a new bundle
// leaves existing file links usable, even during a concurrent render.
func KaTeXAssetDir() (string, error) {
	return katexAssetDir()
}

func materialiseKaTeX() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("katex assets: resolving user cache dir: %w", err)
	}
	return materialiseKaTeXIn(base)
}

func materialiseKaTeXIn(base string) (string, error) {
	cache, err := openKaTeXCache(base)
	if err != nil {
		return "", fmt.Errorf("katex assets: %w", err)
	}
	defer cache.Close()

	tree := embed.KaTeX()
	css, err := fs.ReadFile(tree, embed.KaTeXCSSName)
	if err != nil {
		return "", fmt.Errorf("katex stylesheet: %w", err)
	}
	hash := sha256.New()
	err = fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(tree, name)
		if err != nil {
			return err
		}
		fmt.Fprintf(hash, "%x %s\n", sha256.Sum256(data), name)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("katex assets: hashing: %w", err)
	}

	key := fmt.Sprintf("%x", hash.Sum(nil))
	var stage string
	for generation := 0; ; generation++ {
		name := key
		if generation > 0 {
			name += "-" + strconv.Itoa(generation)
		}
		info, err := cache.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			if stage == "" {
				stage = ".tmp-" + rand.Text()
				if err := cache.Mkdir(stage, 0o700); err != nil {
					return "", fmt.Errorf("katex assets: staging: %w", err)
				}
				// Best effort. Only this call owns the staging name.
				defer cache.RemoveAll(stage)
				if err := stageKaTeX(cache, stage, tree); err != nil {
					return "", fmt.Errorf("katex assets: copying: %w", err)
				}
			}
			// A competing publisher can only install a nonempty directory.
			// This rename installs the whole tree or leaves that winner intact.
			renameErr := cache.Rename(stage, name)
			if renameErr == nil {
				return filepath.Join(cache.Name(), name), nil
			}
			info, err = cache.Lstat(name)
			if err != nil {
				return "", fmt.Errorf("katex assets: publishing: %w", renameErr)
			}
		}
		if err != nil {
			return "", fmt.Errorf("katex assets: checking cache: %w", err)
		}
		if info.IsDir() {
			onDisk, err := cache.ReadFile(filepath.Join(name, embed.KaTeXCSSName))
			if err == nil && bytes.Equal(onDisk, css) {
				return filepath.Join(cache.Name(), name), nil
			}
		}
		// Preserve old links and publish a fresh copy beside a damaged tree.
	}
}

// Pin each physical cache directory before opening its children. Staging
// cleanup must stay inside the cache even if a path is a symlink or junction.
func openKaTeXCache(base string) (*os.Root, error) {
	if err := os.MkdirAll(base, 0o755); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"vellum", "katex", embed.KaTeXVersion} {
		if err := root.Mkdir(name, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			root.Close()
			return nil, err
		}
		info, err := root.Lstat(name)
		if err != nil {
			root.Close()
			return nil, err
		}
		if !info.IsDir() {
			root.Close()
			return nil, fmt.Errorf("%q is not a cache directory", name)
		}
		next, err := root.OpenRoot(name)
		root.Close()
		if err != nil {
			return nil, err
		}
		opened, err := next.Stat(".")
		if err != nil || !os.SameFile(info, opened) {
			next.Close()
			return nil, fmt.Errorf("cache directory %q changed while opening it", name)
		}
		root = next
	}
	return root, nil
}

func stageKaTeX(cache *os.Root, stage string, tree fs.FS) error {
	return fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		dst := filepath.Join(stage, filepath.FromSlash(name))
		if entry.IsDir() {
			return cache.Mkdir(dst, 0o755)
		}
		data, err := fs.ReadFile(tree, name)
		if err != nil {
			return err
		}
		return cache.WriteFile(dst, data, 0o644)
	})
}

// katexFontRefs lists the font files the vendored stylesheet references
// (paths relative to the stylesheet), for the self-consistency test and
// the asset listing.
func katexFontRefs() ([]string, error) {
	var refs []string
	err := fs.WalkDir(embed.KaTeX(), embed.KaTeXFontsDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			refs = append(refs, p)
		}
		return nil
	})
	return refs, err
}
