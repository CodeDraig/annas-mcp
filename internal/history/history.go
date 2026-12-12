package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iosifache/annas-mcp/internal/anna"
	"github.com/iosifache/annas-mcp/internal/env"
	"github.com/iosifache/annas-mcp/internal/publish"
)

type Entry struct {
	AnnaMD5 string    `json:"anna_md5,omitempty"`
	FileMD5 string    `json:"file_md5"`
	Path    string    `json:"path"`
	Method  string    `json:"method"`
	SavedAt time.Time `json:"saved_at"`
	Title   string    `json:"title,omitempty"`
	Authors string    `json:"authors,omitempty"`
	Journal string    `json:"journal,omitempty"`
	DOI     string    `json:"doi,omitempty"`
	ISBNs   []string  `json:"isbns,omitempty"`
}

type Item struct {
	Entry
	Present bool `json:"present"`
}

func directory() (string, error) {
	dir, err := env.UserDirectory()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "history"), nil
}

func Record(saved anna.SavedFile, record anna.Record) error {
	dir, err := directory()
	if err != nil {
		return err
	}
	fileMD5, err := anna.CanonicalMD5(saved.MD5)
	if err != nil {
		return err
	}
	annaMD5, _ := anna.CanonicalMD5(record.MD5)
	key := annaMD5
	if key == "" {
		key = fileMD5
	}
	bucket := filepath.Join(dir, key)
	if err := os.MkdirAll(bucket, 0o700); err != nil {
		return err
	}
	entry := Entry{
		AnnaMD5: annaMD5,
		FileMD5: fileMD5,
		Path:    saved.Path,
		Method:  saved.Method,
		SavedAt: time.Now().UTC(),
		Title:   record.Title,
		Authors: record.Authors,
		Journal: record.Journal,
		DOI:     record.DOI,
		ISBNs:   record.ISBNs,
	}
	staged, err := os.CreateTemp(bucket, ".record-*.part")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	defer staged.Close()
	if err := json.NewEncoder(staged).Encode(entry); err != nil {
		return err
	}
	if err := staged.Sync(); err != nil {
		return err
	}
	if err := staged.Close(); err != nil {
		return err
	}
	name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(staged.Name()), "."), ".part") + ".json"
	return publish.File(staged.Name(), filepath.Join(bucket, name))
}

func List(hash string) ([]Item, error) {
	dir, err := directory()
	if err != nil {
		return nil, err
	}
	items := make([]Item, 0)
	if hash != "" {
		hash, err = anna.CanonicalMD5(hash)
		if err != nil {
			return nil, err
		}
		items, err = appendItems(filepath.Join(dir, hash), items)
		if err != nil {
			return nil, err
		}
	} else {
		buckets, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			return items, nil
		}
		if err != nil {
			return nil, err
		}
		for _, bucket := range buckets {
			if _, err := anna.CanonicalMD5(bucket.Name()); !bucket.IsDir() || err != nil {
				continue
			}
			items, err = appendItems(filepath.Join(dir, bucket.Name()), items)
			if err != nil {
				return nil, err
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].SavedAt.After(items[j].SavedAt) })
	return items, nil
}

func appendItems(dir string, items []Item) ([]Item, error) {
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return items, nil
	}
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if !file.Type().IsRegular() || filepath.Ext(file.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, file.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var entry Entry
		if err := json.Unmarshal(data, &entry); err != nil {
			return nil, fmt.Errorf("read history entry %s: %w", path, err)
		}
		info, err := os.Stat(entry.Path)
		items = append(items, Item{Entry: entry, Present: err == nil && info.Mode().IsRegular()})
	}
	return items, nil
}
