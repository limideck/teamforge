package main

import (
	// Plugin channels.
	_ "github.com/limideck/teamforge/plugins/channels/feishu"
	_ "github.com/limideck/teamforge/plugins/channels/qq"
	_ "github.com/limideck/teamforge/plugins/channels/telegram"
	_ "github.com/limideck/teamforge/plugins/channels/webhook"
	_ "github.com/limideck/teamforge/plugins/channels/weixin"

	// Plugin providers.
	_ "github.com/limideck/teamforge/plugins/providers/anthropic"
	_ "github.com/limideck/teamforge/plugins/providers/openai"
	_ "github.com/limideck/teamforge/plugins/providers/openai-response"

	// Plugin runtimes.
	_ "github.com/limideck/teamforge/internal/reflect"

	// Plugin tools.
	_ "github.com/limideck/teamforge/plugins/tools/webfetch"

	// Code-intelligence tools (Huginn hybrid search engine).
	_ "github.com/limideck/teamforge/plugins/tools/codeintel"

	// Plugin hooks.
	_ "github.com/limideck/teamforge/plugins/hooks/rtk"

	// Plugin sandbox backends.
	_ "github.com/limideck/teamforge/plugins/sandbox"
)
