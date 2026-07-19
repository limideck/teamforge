package codeintelplugin

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	pkgplugins "github.com/limideck/teamforge/pkg/plugins"
	"github.com/limideck/teamforge/pkg/sandbox"
	"github.com/limideck/teamforge/pkg/tools"
)

// fakeHost is a minimal pkgplugins.Host that only collects registered tools.
type fakeHost struct {
	info  pkgplugins.PluginInfo
	tools []pkgplugins.ToolSpec
}

func (h *fakeHost) SetInfo(i pkgplugins.PluginInfo)                   { h.info = i }
func (h *fakeHost) AddAdmin(pkgplugins.AdminSpec)                     {}
func (h *fakeHost) AddTool(s pkgplugins.ToolSpec)                     { h.tools = append(h.tools, s) }
func (h *fakeHost) AddProvider(pkgplugins.ProviderSpec)               {}
func (h *fakeHost) AddChannel(pkgplugins.ChannelSpec)                 {}
func (h *fakeHost) AddHook(pkgplugins.HookSpec)                       {}
func (h *fakeHost) AddRuntime(pkgplugins.RuntimeSpec)                 {}
func (h *fakeHost) AddPromptInventory(pkgplugins.PromptInventorySpec) {}
func (h *fakeHost) AddSystemPrompt(pkgplugins.SystemPromptSpec)       {}
func (h *fakeHost) AddBeforeRun(pkgplugins.BeforeRunSpec)             {}
func (h *fakeHost) AddBeforeToolCall(pkgplugins.BeforeToolCallSpec)   {}
func (h *fakeHost) AddAfterToolResult(pkgplugins.AfterToolResultSpec) {}
func (h *fakeHost) AddSessionEnv(pkgplugins.SessionEnvSpec)           {}
func (h *fakeHost) AddBundledSkill(pkgplugins.BundledSkillSpec)       {}

// loadTools triggers the plugin's init-registered PluginFunc against the fake
// host and returns the built tools.
func loadTools(t *testing.T) map[string]tools.Tool {
	t.Helper()
	fh := &fakeHost{}
	// The plugin registered itself into the default catalog via init(); invoke
	// its PluginFunc through the plugin type directly.
	p, ok := pkgplugins.Get(pluginID)
	if !ok {
		t.Fatalf("plugin %q not registered", pluginID)
	}
	p.Register(fh)

	build := pkgplugins.ToolContext{
		Paths:   pkgplugins.ToolPaths{TeamForgeHome: t.TempDir()},
		Runtime: sandbox.NopSession(),
	}
	out := make(map[string]tools.Tool)
	for _, spec := range fh.tools {
		tool, err := spec.Build(build)
		if err != nil {
			t.Fatalf("build %s: %v", spec.Name, err)
		}
		out[spec.Name] = tool
	}
	return out
}

func TestCodeIntelPlugin_RegistersTools(t *testing.T) {
	t.Setenv("STELLA_CODEINTEL_OLLAMA_URL", "http://127.0.0.1:0")

	tools := loadTools(t)
	if len(tools) != 2 {
		t.Fatalf("expected 2 codeintel tools, got %d", len(tools))
	}
	for _, name := range []string{"code_index", "code_search"} {
		if _, ok := tools[name]; !ok {
			t.Errorf("expected tool %q to be registered", name)
		}
	}
}

func TestCodeIntelPlugin_IndexThenSearch(t *testing.T) {
	t.Setenv("STELLA_CODEINTEL_OLLAMA_URL", "http://127.0.0.1:0")

	tools := loadTools(t)
	indexTool, ok := tools["code_index"]
	if !ok {
		t.Fatal("code_index not registered")
	}
	searchTool, ok := tools["code_search"]
	if !ok {
		t.Fatal("code_search not registered")
	}

	dir := t.TempDir()
	src := "package demo\n\nfunc Authenticate(user string) bool { return user != \"\" }"
	if err := os.WriteFile(filepath.Join(dir, "auth.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := indexTool.Execute(context.Background(), map[string]any{"path": dir}); err != nil {
		t.Fatalf("code_index: %v", err)
	}
	out, err := searchTool.Execute(context.Background(), map[string]any{"query": "Authenticate", "limit": 1})
	if err != nil {
		t.Fatalf("code_search: %v", err)
	}
	if out == "" || !contains(out, "auth.go") {
		t.Fatalf("expected auth.go in search output, got %q", out)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
