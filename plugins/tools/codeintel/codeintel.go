// Package codeintelplugin registers the code-intelligence tools as a TeamForge
// plugin. During the integration phase it shares the process-wide
// *codeintel.Indexer (codeintel.Default), which is backed by an Ollama embedder
// by default. The index lives in memory; persistence to PostgreSQL (pgvector +
// symbol graph) arrives in the refactor phase.
package codeintelplugin

import (
	"github.com/limideck/teamforge/internal/codeintel"
	pkgplugins "github.com/limideck/teamforge/pkg/plugins"
	"github.com/limideck/teamforge/pkg/tools"
)

const pluginID = "tool/codeintel"

func init() {
	pkgplugins.Register(pluginID, pkgplugins.PluginFunc(func(host pkgplugins.Host) {
		host.SetInfo(pkgplugins.PluginInfo{
			ID:           pluginID,
			Kind:         "tool",
			Name:         "codeintel",
			DisplayName:  "Code Intelligence",
			Description:  "Hybrid (BM25 + vector) code search over a local repository.",
			AdminVisible: true,
			Capabilities: []string{
				pkgplugins.CapabilityTool,
			},
		})

		host.AddTool(pkgplugins.ToolSpec{
			PluginID:    pluginID,
			Name:        "code_index",
			Description: "Index a local directory or repository for semantic code search.",
			Build: func(_ pkgplugins.ToolContext) (tools.Tool, error) {
				return codeintel.NewTools(codeintel.Default()).Tools()[0], nil
			},
		})
		host.AddTool(pkgplugins.ToolSpec{
			PluginID:    pluginID,
			Name:        "code_search",
			Description: "Hybrid (BM25 + vector) search over the indexed codebase.",
			Build: func(_ pkgplugins.ToolContext) (tools.Tool, error) {
				return codeintel.NewTools(codeintel.Default()).Tools()[1], nil
			},
		})
	}))
}
