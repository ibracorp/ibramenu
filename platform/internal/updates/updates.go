// Package updates finds out whether a newer IBRAMENU has been released.
//
// Once a day it reads the list of releases from GitHub, where IBRAMENU is
// published. The request carries nothing about this installation: no
// version, no name, no identifier. GitHub sees the address it comes from,
// as it does when the image is pulled. The owner turns it off with
// IBRAMENU_UPDATE_CHECK=off, and a demo never asks.
//
// Nothing is downloaded or installed. The web interface only tells the
// administrators that there is a newer version, and where to read about it.
package updates

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/release"
)

const (
	// listURL is where GitHub lists the releases of the project.
	listURL = "https://api.github.com/repos/ibracorp/ibramenu/releases?per_page=30"
	// pageURL is where people read about a release. The version is added.
	pageURL = "https://github.com/ibracorp/ibramenu/releases/tag/v"
	// every is how often the list is read.
	every = 24 * time.Hour
	// first is how long after a start the list is read the first time, so
	// that a machine that restarts over and over does not ask each time.
	first = time.Minute
)

// Release is a version that is newer than the one that runs.
type Release struct {
	Version string `json:"version"`
	// URL is the page with the release notes.
	URL string `json:"url"`
}

// Checker remembers the newest release it has seen. It keeps nothing on disk.
type Checker struct {
	current string
	url     string
	client  *http.Client

	mu    sync.Mutex
	newer *Release
}

// New returns a checker for an IBRAMENU of the version current.
func New(current string) *Checker {
	return NewFrom(current, listURL)
}

// NewFrom is New with another address for the list of releases, for tests.
func NewFrom(current, url string) *Checker {
	return &Checker{current: current, url: url, client: &http.Client{Timeout: 20 * time.Second}}
}

// Run reads the list a minute after the start and then once a day, until
// ctx ends. A failure is no more than a line in the log: the next day is
// soon enough.
func (c *Checker) Run(ctx context.Context) {
	timer := time.NewTimer(first)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if err := c.Check(ctx); err != nil && ctx.Err() == nil {
			slog.Info("couldn't check for a new version of IBRAMENU, and will try again tomorrow (IBRAMENU_UPDATE_CHECK=off turns the check off)", "error", err)
		}
		timer.Reset(every)
	}
}

// Newer returns the newest release that is newer than the version that
// runs, if the last check found one.
func (c *Checker) Newer() (Release, bool) {
	if c == nil {
		return Release{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.newer == nil {
		return Release{}, false
	}
	return *c.newer, true
}

// Check reads the list of releases once.
func (c *Checker) Check(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return err
	}
	// GitHub wants a name here. It is the same for every installation.
	request.Header.Set("User-Agent", "IBRAMENU")
	request.Header.Set("Accept", "application/vnd.github+json")
	response, err := c.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub answered with code %d", response.StatusCode)
	}
	// Release notes are part of the list, so it is not small.
	raw, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return err
	}
	var list []entry
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("GitHub's answer is not a list of releases: %w", err)
	}
	found := newest(c.current, list)
	c.mu.Lock()
	defer c.mu.Unlock()
	if found == "" {
		c.newer = nil
		return nil
	}
	if c.newer == nil || c.newer.Version != found {
		slog.Info("a newer version of IBRAMENU is available", "version", found, "runs now", c.current, "read about it", pageURL+found)
	}
	c.newer = &Release{Version: found, URL: pageURL + found}
	return nil
}

// entry is what is read of one release in GitHub's list.
type entry struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// published is the form of a version that IBRAMENU 3 or later is released
// under: 3.0.1 or 3.0.1-preview.2.
var published = regexp.MustCompile(`^([3-9]|[1-9][0-9]+)\.[0-9]+\.[0-9]+(-preview\.[1-9][0-9]*)?$`)

// newest picks the newest version in the list that is newer than current,
// or "" when there is none.
//
// The repository also holds the releases of IBRAMENU 2, which are a
// different program: only version 3 and later count. Someone who runs a
// full release is not told about previews. Someone who runs a preview, or a
// build of the code, is.
func newest(current string, list []entry) string {
	previews := strings.Contains(current, "-")
	best := ""
	for _, e := range list {
		version, ok := strings.CutPrefix(e.Tag, "v")
		if !ok || e.Draft || (e.Prerelease || strings.Contains(version, "-")) && !previews {
			continue
		}
		// Anything that is not a version in IBRAMENU's own form is skipped,
		// so the name that ends up on the page is one this program checked.
		if !published.MatchString(version) {
			continue
		}
		if newer, err := release.Newer(version, current); err != nil || !newer {
			continue
		}
		if best != "" {
			if newer, _ := release.Newer(version, best); !newer {
				continue
			}
		}
		best = version
	}
	return best
}
