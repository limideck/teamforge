package server

import (
	"context"
	"fmt"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/limideck/teamforge/internal/auth"
	"github.com/limideck/teamforge/internal/authz"
	"github.com/limideck/teamforge/internal/config"
	appdb "github.com/limideck/teamforge/internal/db"
	"github.com/limideck/teamforge/internal/db/dbtest"
	lcmmemory "github.com/limideck/teamforge/internal/memory/lcm"
	"github.com/limideck/teamforge/internal/notify"
	"github.com/limideck/teamforge/internal/pluginhost"
	cfgstore "github.com/limideck/teamforge/internal/store"
	pkgchannel "github.com/limideck/teamforge/pkg/channel"
	pkgplugins "github.com/limideck/teamforge/pkg/plugins"
	weixinplugin "github.com/limideck/teamforge/plugins/channels/weixin"
)

type weixinNoopChannel struct{}

func (c *weixinNoopChannel) Name() string                                              { return "weixin" }
func (c *weixinNoopChannel) Start(ctx context.Context) error                           { <-ctx.Done(); return ctx.Err() }
func (c *weixinNoopChannel) Stop()                                                     {}
func (c *weixinNoopChannel) Notify(_ context.Context, _ pkgchannel.Notification) error { return nil }

type testWeixinHandler struct{}

func (testWeixinHandler) HandleIncoming(ctx context.Context, msg pkgchannel.IncomingMessage, command, args string) (string, bool, *pkgchannel.ChatStream, error) {
	return "", false, nil, nil
}
func (testWeixinHandler) ListModels() []pkgchannel.ModelOption     { return nil }
func (testWeixinHandler) SwitchModel(provider, model string) error { return nil }
func (testWeixinHandler) ListAgents(ctx context.Context, msg pkgchannel.IncomingMessage) ([]pkgchannel.AgentInfo, string, error) {
	return nil, "", nil
}

func (testWeixinHandler) SwitchAgent(ctx context.Context, msg pkgchannel.IncomingMessage, agentSlug string) error {
	return nil
}

func TestSaveWeixinCredentialsUsesPluginHost(t *testing.T) {
	db := dbtest.New(t)

	store := cfgstore.NewDBStore(db)
	ctx := context.Background()
	if err := store.Seed(ctx); err != nil {
		t.Fatalf("Seed: %v", err)
	}

	as := appdb.NewAuthStore(db)
	mem, err := lcmmemory.New(db, nil, nil)
	if err != nil {
		t.Fatalf("Build lcm provider: %v", err)
	}
	dispatcher := notify.NewDispatcher()
	channelRuntimeServices := pluginhost.NewChannelRuntimeServices()
	channelRuntimeServices.Set(context.Background(), testWeixinHandler{}, dispatcher)
	t.Cleanup(auth.SetBcryptCostForTesting(bcrypt.MinCost))
	runtimeCtx, cancelRuntime := context.WithCancel(context.Background())
	t.Cleanup(cancelRuntime)
	resetWeixin := weixinplugin.SetRuntimeFactoryForTesting(func(pkgplugins.Platform) (pkgplugins.Runtime, error) {
		return weixinplugin.NewWeixinManagedRuntime(weixinplugin.WeixinRuntimeDeps{
			Parent:  runtimeCtx,
			Handler: testWeixinHandler{},
			NewChannel: func(_ pkgchannel.WeixinConfig, _ pkgchannel.Handler) (pkgchannel.Channel, error) {
				return &weixinNoopChannel{}, nil
			},
		}), nil
	})
	t.Cleanup(resetWeixin)
	phost := pluginhost.New(store, pluginhost.WithChannelRuntimeServices(channelRuntimeServices))
	if err := phost.LoadDefaultCatalog(); err != nil {
		t.Fatalf("LoadDefaultCatalog: %v", err)
	}
	srv := newTestServer(t, store, as, mem, db, phost)

	status := WeixinQRCodeStatus{
		Status:      "confirmed",
		BotToken:    "wx-token",
		BaseURL:     "https://wx.example",
		ILinkBotID:  "bot-1",
		ILinkUserID: "user-1",
	}
	authority, err := authz.NewUserAuthority("admin", true)
	if err != nil {
		t.Fatal(err)
	}
	access, err := srv.controlPlane.Begin(ctx, authority)
	if err != nil {
		t.Fatal(err)
	}
	operation, err := access.ManageChannel(pkgchannel.PlatformWeixin)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.saveWeixinCredentials(ctx, operation, status); err != nil {
		t.Fatalf("saveWeixinCredentials: %v", err)
	}

	plugin, err := store.GetPlugin(ctx, config.PluginID(config.PluginKindChannel, pkgchannel.PlatformWeixin))
	if err != nil {
		t.Fatalf("GetPlugin: %v", err)
	}
	if plugin.Config["bot_token"] != "wx-token" {
		t.Fatalf("bot_token = %#v, want %q", plugin.Config["bot_token"], "wx-token")
	}

	runtimeStatus, err := phost.Status(ctx, config.PluginID(config.PluginKindChannel, pkgchannel.PlatformWeixin))
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	payload, ok := runtimeStatus.(map[string]any)
	if !ok {
		t.Fatalf("status payload type = %T, want map[string]any", runtimeStatus)
	}
	if got := fmt.Sprint(payload["state"]); got != "running" {
		t.Fatalf("state = %#v, want %q", payload["state"], "running")
	}
}
