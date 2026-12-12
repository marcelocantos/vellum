// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/marcelocantos/vellum/confluence"
	"golang.org/x/term"
)

func runPublish(args []string) error {
	if len(args) > 0 && (args[0] == "auth" || args[0] == "--help" || args[0] == "-help") {
		if args[0] == "--help" || args[0] == "-help" {
			printPublishUsage()
			return nil
		}
		return runPublishAuth(args[1:])
	}
	var space, page, parent, title string
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--help" || a == "-help":
			printPublishUsage()
			return nil
		case a == "--space" || a == "--page" || a == "--parent" || a == "--title":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			switch a {
			case "--space":
				space = args[i]
			case "--page":
				page = args[i]
			case "--parent":
				parent = args[i]
			case "--title":
				title = args[i]
			}
		case strings.HasPrefix(a, "--space="):
			space = a[len("--space="):]
		case strings.HasPrefix(a, "--page="):
			page = a[len("--page="):]
		case strings.HasPrefix(a, "--parent="):
			parent = a[len("--parent="):]
		case strings.HasPrefix(a, "--title="):
			title = a[len("--title="):]
		case strings.HasPrefix(a, "-"):
			return unknownPublishFlag(a)
		default:
			positional = append(positional, a)
		}
	}
	if len(positional) != 1 {
		printPublishUsage()
		return fmt.Errorf("publish: exactly one Markdown file is required")
	}
	res, err := confluence.Publish(context.Background(), confluence.Request{
		Path:     positional[0],
		Space:    space,
		PageID:   page,
		ParentID: parent,
		Title:    title,
	})
	if err != nil {
		return err
	}
	fmt.Println(res.URL)
	return nil
}

func runPublishAuth(args []string) error {
	for _, a := range args {
		if a == "--help" || a == "-help" {
			printPublishUsage()
			return nil
		}
		if strings.HasPrefix(a, "-") {
			return unknownPublishFlag(a)
		}
		return fmt.Errorf("publish auth reads the site, email, and token from stdin and takes no arguments")
	}
	fmt.Fprintln(os.Stderr, "Enter the Confluence site origin, the account email, and the API token, one per line.")
	sc := bufio.NewScanner(os.Stdin)
	fd := int(os.Stdin.Fd())
	read := func(what string) (string, error) {
		if term.IsTerminal(fd) {
			fmt.Fprintf(os.Stderr, "%s: ", what)
			line, err := term.ReadPassword(fd)
			fmt.Fprintln(os.Stderr)
			if err != nil {
				return "", fmt.Errorf("confluence: reading %s: %w", what, err)
			}
			return strings.TrimSpace(string(line)), nil
		}
		if !sc.Scan() {
			if err := sc.Err(); err != nil {
				return "", fmt.Errorf("confluence: reading %s: %w", what, err)
			}
			return "", fmt.Errorf("confluence: expected the site, email, and token on stdin")
		}
		return strings.TrimSpace(sc.Text()), nil
	}
	site, err := read("site")
	if err != nil {
		return err
	}
	email, err := read("email")
	if err != nil {
		return err
	}
	token, err := read("token")
	if err != nil {
		return err
	}
	if err := confluence.StoreCredential(confluence.Credential{Site: site, Email: email, Token: token}); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Stored the Confluence credential in the OS keychain.")
	return nil
}

func unknownConvertFlag(a string) error {
	err := unknownPublishFlag(a)
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.HasPrefix(msg, "unknown flag: ") {
		return fmt.Errorf("unknown flag for convert: %s", strings.TrimPrefix(msg, "unknown flag: "))
	}
	return err
}

func unknownPublishFlag(a string) error {
	name, _, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
	switch name {
	case "token", "password", "secret", "api-token", "email", "apikey", "api-key":
		return fmt.Errorf("confluence: --%s is not a flag; the credential is read from the OS keychain (`vellum publish auth`)", name)
	}
	if hasValue {
		return fmt.Errorf("unknown flag: --%s", name)
	}
	return fmt.Errorf("unknown flag: %s", a)
}

func printPublishUsage() {
	fmt.Print(`Usage: vellum publish [--space KEY] [--page ID] [--parent ID] [--title TEXT] <file.md>
       vellum publish auth

Publish a Markdown file to a Confluence Cloud page. The first run creates
the page and saves its id and version in the file's front matter.
The next run updates that same page as the next version.

Relative PNG, JPEG, and SVG images inside the Markdown file's folder are
uploaded. An image whose bytes have not changed is left in place. A missing
image fails before the page is changed, and the error names the file.
If the page changed in Confluence since the last publish, compare the
Confluence page with your Markdown before updating it again.

The site, email, and API token are read from the OS keychain. They are not
flags, config, or environment variables. vellum publish auth reads them from
stdin, one per line, with terminal echo disabled.

Options:
  --space <key>       Space key. Required when the file has no page id yet.
  --page <id>         Update this page instead of the id in front matter.
  --parent <id>       Parent page id, used when creating a page.
  --title <text>      Page title. Defaults to front matter, the first heading,
                      or the file name.
  --help              Show this help

Examples:
  vellum publish auth
  vellum publish --space SD notes.md
  vellum publish notes.md
`)
}
