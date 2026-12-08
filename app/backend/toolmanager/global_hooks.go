package toolmanager

import (
	"errors"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
	"nexussds.com/jobrunr/app/persistence"
	"nexussds.com/jobrunr/app/queue"
)

// GlobalHooksFile is the file in the tools folder that holds the global event
// scripts. It does not end in .tool.yaml, so it is never listed as a tool.
const GlobalHooksFile = "global_hooks.yaml"

// GlobalHooks are event scripts that run around every tool: the global before
// script first, then the tool's own, and after the job the tool's after script
// and then the global one. They are given the same variables as a tool's event
// scripts (the job's tool_name, job_id, ... see EventScript).
type GlobalHooks struct {
	Before EventScript `yaml:"before,omitempty" json:"before"`
	After  EventScript `yaml:"after,omitempty" json:"after"`
	// BeforeFile runs before each CSV file is created in the output folder, for
	// every tool that saves CSV files; it runs before the tool's own.
	BeforeFile EventScript `yaml:"before_file,omitempty" json:"before_file"`
	// AfterFile runs after each CSV file is created in the output folder, after
	// the tool's own.
	AfterFile EventScript `yaml:"after_file,omitempty" json:"after_file"`
}

// asTool lets the global scripts reuse the tool's file loading, validation and
// rendering.
func (g GlobalHooks) asTool() *Tool {
	return &Tool{Title: "global hooks", Before: g.Before, After: g.After, BeforeFile: g.BeforeFile, AfterFile: g.AfterFile}
}

func globalHooksPath() (string, error) {
	dir, err := filepath.Abs(persistence.SpecialFolders["tools"])
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, GlobalHooksFile), nil
}

// ReadGlobalHooks returns the global event scripts (none if the file does not
// exist). Scripts given as a file are loaded, so Script holds the text. A bad
// file is an error: jobs are refused rather than run without the scripts the
// operator expects.
func ReadGlobalHooks() (GlobalHooks, error) {
	p, err := globalHooksPath()
	if err != nil {
		return GlobalHooks{}, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return GlobalHooks{}, nil
	} else if err != nil {
		return GlobalHooks{}, err
	}
	var g GlobalHooks
	if err := yaml.Unmarshal(b, &g); err != nil {
		return GlobalHooks{}, errors.Join(ErrInvalidTool, errors.New("global_hooks.yaml: "+err.Error()))
	}
	t := g.asTool()
	if _, err := t.loadExternal(); err != nil { // content stays loaded
		return GlobalHooks{}, errors.Join(ErrInvalidTool, err)
	}
	if err := t.validateHooks(); err != nil {
		return GlobalHooks{}, err
	}
	return GlobalHooks{Before: t.Before, After: t.After, BeforeFile: t.BeforeFile, AfterFile: t.AfterFile}, nil
}

// WriteGlobalHooks validates and saves the global event scripts. Empty scripts
// remove the file's content (the file itself is deleted when both are empty).
func WriteGlobalHooks(g GlobalHooks) error {
	t := g.asTool()
	restore, err := t.loadExternal()
	if err != nil {
		return errors.Join(ErrInvalidTool, err)
	}
	if err := t.validateHooks(); err != nil {
		restore()
		return err
	}
	restore() // keep only the file references in what is saved
	p, err := globalHooksPath()
	if err != nil {
		return err
	}
	if t.Before.Empty() && t.After.Empty() && t.BeforeFile.Empty() && t.AfterFile.Empty() {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	out, err := yaml.Marshal(GlobalHooks{Before: t.Before, After: t.After, BeforeFile: t.BeforeFile, AfterFile: t.AfterFile})
	if err != nil {
		return err
	}
	return os.WriteFile(p, out, 0o644)
}

// Embedded reports whether a global script is Lua or JavaScript.
func (g GlobalHooks) Embedded() bool { return g.asTool().UsesEmbeddedScripts() }

// Render builds the global before and after hooks, labelled so their output
// reads "[global before]" / "[global after]".
func (g GlobalHooks) Render(args map[string]any, globals map[string]string, extraEnv []string) (before, after *queue.Hook, err error) {
	before, after, err = g.asTool().RenderHooks(args, globals, extraEnv)
	if before != nil {
		before.Label = "global before"
	}
	if after != nil {
		after.Label = "global after"
	}
	return
}

// RenderBeforeFile builds the global before_file hook, labelled "global before_file".
func (g GlobalHooks) RenderBeforeFile(args map[string]any, globals map[string]string, extraEnv []string) (*queue.Hook, error) {
	h, err := g.asTool().RenderBeforeFile(args, globals, extraEnv)
	if h != nil {
		h.Label = "global before_file"
	}
	return h, err
}

// RenderAfterFile builds the global after_file hook, labelled "global after_file".
func (g GlobalHooks) RenderAfterFile(args map[string]any, globals map[string]string, extraEnv []string) (*queue.Hook, error) {
	h, err := g.asTool().RenderAfterFile(args, globals, extraEnv)
	if h != nil {
		h.Label = "global after_file"
	}
	return h, err
}
