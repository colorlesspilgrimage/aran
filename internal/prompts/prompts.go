// Package prompts is the versioned prompt registry. Prompts are plain text
// files under files/<task>/<version>.md, embedded at build time, addressed by
// task and version so every LLM call records which prompt produced it.
package prompts

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// Task names. Keep these stable: they are written to llm_call.task.
const (
	TaskClassifyInbound = "classify_inbound"
	TaskPlanNextAction  = "plan_next_action"
	TaskDraftMessage    = "draft_message"
	TaskExtractFields   = "extract_fields"
	TaskSummarizeCase   = "summarize_case"
)

//go:embed files
var files embed.FS

// Prompt is one versioned prompt template.
type Prompt struct {
	Task     string
	Version  string
	Template string
}

// Registry holds every embedded prompt.
type Registry struct {
	byKey map[string]Prompt
}

// Load reads the embedded prompt files.
func Load() (*Registry, error) {
	r := &Registry{byKey: map[string]Prompt{}}
	err := fs.WalkDir(files, "files", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		b, rerr := files.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		task := path.Base(path.Dir(p))
		version := strings.TrimSuffix(path.Base(p), ".md")
		r.byKey[task+"@"+version] = Prompt{Task: task, Version: version, Template: string(b)}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

// Get returns a specific prompt version.
func (r *Registry) Get(task, version string) (Prompt, error) {
	if r == nil {
		return Prompt{}, errors.New("prompts: registry is nil")
	}
	p, ok := r.byKey[task+"@"+version]
	if !ok {
		return Prompt{}, fmt.Errorf("prompts: no prompt %s@%s", task, version)
	}
	return p, nil
}

// Latest returns the highest version for a task.
func (r *Registry) Latest(task string) (Prompt, error) {
	if r == nil {
		return Prompt{}, errors.New("prompts: registry is nil")
	}
	var best Prompt
	found := false
	for k, p := range r.byKey {
		if p.Task != task {
			continue
		}
		if !found || versionLess(best.Version, p.Version) {
			best = p
			found = true
			_ = k
		}
	}
	if !found {
		return Prompt{}, fmt.Errorf("prompts: no prompt for task %s", task)
	}
	return best, nil
}

// Render substitutes {{key}} placeholders. Unknown placeholders are left as-is
// so a missing variable is visible in the audit trail rather than silently blank.
func (r *Registry) Render(task, version string, vars map[string]string) (Prompt, string, error) {
	var p Prompt
	var err error
	if version == "" {
		p, err = r.Latest(task)
	} else {
		p, err = r.Get(task, version)
	}
	if err != nil {
		return Prompt{}, "", err
	}
	out := p.Template
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{{"+k+"}}", v)
	}
	return p, out, nil
}

// List returns every prompt, sorted by task then version.
func (r *Registry) List() []Prompt {
	if r == nil {
		return nil
	}
	out := make([]Prompt, 0, len(r.byKey))
	for _, p := range r.byKey {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Task != out[j].Task {
			return out[i].Task < out[j].Task
		}
		return versionLess(out[j].Version, out[i].Version)
	})
	return out
}

// versionLess reports whether a sorts before b ("v2" < "v10").
func versionLess(a, b string) bool {
	an := atoi(strings.TrimPrefix(a, "v"))
	bn := atoi(strings.TrimPrefix(b, "v"))
	if an != bn {
		return an < bn
	}
	return a < b
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return -1
		}
		n = n*10 + int(r-'0')
	}
	return n
}
