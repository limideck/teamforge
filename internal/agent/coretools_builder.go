package agent

import (
	agentsandbox "github.com/limideck/teamforge/internal/agent/sandbox"
	pkgplugins "github.com/limideck/teamforge/pkg/plugins"
	pkgsandbox "github.com/limideck/teamforge/pkg/sandbox"
	pkgtools "github.com/limideck/teamforge/pkg/tools"
)

// buildSandboxCoreTools creates core tools using the active sandbox session.
func buildSandboxCoreTools(session pkgsandbox.Session, bc pkgplugins.ToolBuildContext, sessionSecretValues *agentsandbox.SessionSecretValues) []pkgtools.Tool {
	if session == nil {
		return nil
	}
	return agentsandbox.NewTools(session, bc.Paths.ToolsBinDir, bc.Paths.ProjectRoot, sessionSecretValues)
}
