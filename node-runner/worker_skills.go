package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

func (c *cache) workerPinPath(id string) string {
	return filepath.Join(filepath.Dir(c.root), "worker-skills", id+".json")
}

func (c *cache) retiredPath() string {
	return filepath.Join(filepath.Dir(c.root), "retired-skills.json")
}

// Called with the cache lock held, before reclaiming the retired snapshot.
func (c *cache) saveRetiredSkills() {
	body, _ := json.Marshal(c.retired)
	if err := writePrivateFile(filepath.Dir(c.root), c.retiredPath(), body); err != nil {
		log.Printf("could not persist retired skill record: %v", err)
	}
}

// Pins are durable while a Worker waits for a decision, including across
// websocket reconnects and runner restarts.
func (c *cache) restoreWorkerPins() {
	state := filepath.Dir(c.root)
	dir, _ := privateStatePath(state, filepath.Dir(c.workerPinPath("")), false)
	var entries []os.DirEntry
	if info, err := os.Lstat(dir); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		entries, _ = os.ReadDir(dir)
	}
	for _, entry := range entries {
		id := entry.Name()
		if len(id) != 37 || !validID.MatchString(id[:32]) || id[32:] != ".json" {
			continue
		}
		b, err := readPrivateState(state, c.workerPinPath(id[:32]), 5<<20)
		var skills []protocol.Skill
		if err != nil || json.Unmarshal(b, &skills) != nil || len(skills) > 50 {
			continue
		}
		valid := true
		for _, s := range skills {
			if !validID.MatchString(s.ID) || s.Version < 1 || !validHash.MatchString(s.Hash) || !validReferences(s.References) {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		if c.workerPins == nil {
			c.workerPins = map[string][]protocol.Skill{}
		}
		c.workerPins[id[:32]] = skills
		for _, s := range skills {
			c.mark(s)
		}
	}
	// Replay retirements only after restoring all pins, so cleanup cannot
	// reclaim a version still referenced by a waiting worker.
	var retired map[string]bool
	if b, err := readPrivateState(state, c.retiredPath(), 16<<20); err == nil && json.Unmarshal(b, &retired) == nil {
		for key, yes := range retired {
			if !yes {
				continue
			}
			id, version, hasVersion := strings.Cut(key, "/")
			if !validID.MatchString(id) {
				continue
			}
			v := 0
			if hasVersion {
				var e error
				v, e = strconv.Atoi(version)
				if e != nil || v <= 0 {
					continue
				}
			}
			c.retire(id, v)
		}
	}
}

func (c *cache) holdWorkerSkills(ctx context.Context, j protocol.Job) ([]string, error) {
	c.mu.Lock()
	prior, pinned := c.workerPins[j.ID]
	c.mu.Unlock()
	if pinned && !slices.EqualFunc(sortedSkillManifest(prior), sortedSkillManifest(j.Skills), func(a, b protocol.Skill) bool {
		return a.ID == b.ID && a.Version == b.Version && a.Hash == b.Hash && slices.Equal(a.References, b.References)
	}) {
		return nil, errors.New("worker skill manifest changed")
	}
	files := []string{}
	acquired := []protocol.Skill{}
	ok := false
	defer func() {
		if !ok || pinned {
			for _, s := range acquired {
				c.release(s)
			}
		}
	}()
	for _, s := range j.Skills {
		f, _, err := c.get(ctx, j, s)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
		acquired = append(acquired, s)
	}
	if !pinned && len(j.Skills) > 0 {
		data, _ := json.Marshal(j.Skills)
		if err := writePrivateFile(filepath.Dir(c.root), c.workerPinPath(j.ID), data); err != nil {
			return nil, err
		}
		c.mu.Lock()
		if c.workerPins == nil {
			c.workerPins = map[string][]protocol.Skill{}
		}
		c.workerPins[j.ID] = append([]protocol.Skill(nil), j.Skills...)
		c.mu.Unlock()
	}
	ok = true
	return files, nil
}

func (c *cache) releaseWorkerSkills(id string) {
	c.mu.Lock()
	skills, ok := c.workerPins[id]
	delete(c.workerPins, id)
	c.mu.Unlock()
	if !ok {
		return
	}
	removePrivateState(filepath.Dir(c.root), c.workerPinPath(id))
	for _, s := range skills {
		c.release(s)
	}
}

func sortedSkillManifest(skills []protocol.Skill) []protocol.Skill {
	result := slices.Clone(skills)
	for i := range result {
		result[i].References = slices.Clone(result[i].References)
		slices.SortFunc(result[i].References, func(a, b protocol.SkillReference) int {
			return cmp.Or(strings.Compare(a.Path, b.Path), cmp.Compare(a.Size, b.Size), strings.Compare(a.Hash, b.Hash))
		})
	}
	slices.SortFunc(result, func(a, b protocol.Skill) int {
		return cmp.Or(strings.Compare(a.ID, b.ID), cmp.Compare(a.Version, b.Version), strings.Compare(a.Hash, b.Hash))
	})
	return result
}
