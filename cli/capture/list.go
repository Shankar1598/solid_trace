package capture

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// ListFile is the local cache of the captured repositories list in the
// config directory.
const ListFile = "captured-repositories.json"

// CachedList is the captured repositories list kept on the machine for a
// sign-in: the Organization's slug, the entries, the task-list entries
// (none in a file of an older CLI) and when they came.
type CachedList struct {
	Signin               string    `json:"signin"`
	FetchedAt            time.Time `json:"fetched_at"`
	Organization         string    `json:"organization"`
	Repositories         []string  `json:"captured_repositories"`
	TaskListRepositories []string  `json:"task_list_repositories,omitempty"`
}

// list is the captured repositories list: the cached one while it is
// younger than ListLasts and of the same sign-in, else a new one from the
// server. With no list in hand it is an error, and nothing is sent.
func (c *Capturer) list(ctx context.Context) ([]string, error) {
	path := filepath.Join(c.Dir, ListFile)
	now := c.Now()
	if cached, ok := ReadCachedList(c.Dir, c.Signin); ok {
		if age := now.Sub(cached.FetchedAt); age >= 0 && age < ListLasts {
			return cached.Repositories, nil
		}
	}
	answer, err := c.API.CapturedRepositories(ctx)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(CachedList{Signin: c.Signin, FetchedAt: now, Organization: answer.Organization.Slug,
		Repositories: answer.Repositories, TaskListRepositories: answer.TaskListRepositories})
	if err == nil {
		if err := writeFile(path, data); err != nil {
			c.Log("keep the captured repositories list: %v", err)
		}
	}
	return answer.Repositories, nil
}

// ReadCachedList reads the list kept on the machine for the sign-in. ok is
// false when none is kept.
func ReadCachedList(dir, signin string) (list CachedList, ok bool) {
	data, err := os.ReadFile(filepath.Join(dir, ListFile))
	if err != nil || json.Unmarshal(data, &list) != nil || list.Signin != signin || list.Repositories == nil {
		return CachedList{}, false
	}
	return list, true
}

// writeFile replaces a file in one step, with mode 0600.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
