package cli

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"

	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

// Register injects the built-in CLI commands. Command implementations only
// touch Client and standard data, so the core stays decoupled from protocol.
func Register(registry *tvbox.Registry) error {
	registrations := []func(*tvbox.Registry) error{
		registerStatus,
		registerToggle,
		registerSearch,
		registerRefresh,
		registerDanmaku,
		registerDoctor,
		registerVersion,
		registerSelfVersion,
		registerUpdate,
	}
	for _, action := range []tvbox.ControlAction{
		tvbox.ActionPlay,
		tvbox.ActionPause,
		tvbox.ActionStop,
		tvbox.ActionPrev,
		tvbox.ActionNext,
		tvbox.ActionRepeat,
		tvbox.ActionReplay,
	} {
		action := action
		registrations = append(registrations, func(registry *tvbox.Registry) error {
			return registerControl(registry, action)
		})
	}

	for _, register := range registrations {
		if err := register(registry); err != nil {
			return err
		}
	}
	return nil
}

// init is the plugin entry point used by the root main.go via a normal import
// of this package. External plugins follow the same convention: blank import +
// init().
func init() {
	if err := Register(tvbox.DefaultRegistry()); err != nil {
		panic(fmt.Sprintf("cli: register built-in commands: %v", err))
	}
}

func registerStatus(registry *tvbox.Registry) error {
	return registry.RegisterCommand(tvbox.Command{
		Name:    "status",
		Usage:   "status",
		Summary: "读取当前播放快照",
		Run: func(ctx context.Context, client *tvbox.Client, _ []string) (any, string, error) {
			session, err := client.Status(ctx)
			if err != nil {
				return nil, "", err
			}
			if session == nil {
				return newStatusData(nil), "no playback session", nil
			}
			return newStatusData(session), formatSession(session), nil
		},
	})
}

func registerControl(registry *tvbox.Registry, action tvbox.ControlAction) error {
	return registry.RegisterCommand(tvbox.Command{
		Name:    string(action),
		Usage:   string(action),
		Summary: controlSummary(action),
		Run: func(ctx context.Context, client *tvbox.Client, _ []string) (any, string, error) {
			result, err := client.ControlAndVerify(ctx, action)
			if err != nil {
				return newControlData(result), "", err
			}
			return newControlData(result), formatControl(result), nil
		},
	})
}

func registerToggle(registry *tvbox.Registry) error {
	return registry.RegisterCommand(tvbox.Command{
		Name:    "toggle",
		Usage:   "toggle",
		Aliases: []string{"resume-pause"},
		Summary: "根据当前状态播放/暂停",
		Run: func(ctx context.Context, client *tvbox.Client, _ []string) (any, string, error) {
			result, err := client.Toggle(ctx)
			if err != nil {
				return newControlData(result), "", err
			}
			return newControlData(result), formatControl(result), nil
		},
	})
}

func registerSearch(registry *tvbox.Registry) error {
	return registry.RegisterCommand(tvbox.Command{
		Name:    "search",
		Usage:   "search <word>",
		Summary: "让电视端用当前源搜索（结果只在电视屏幕）",
		Run: func(ctx context.Context, client *tvbox.Client, args []string) (any, string, error) {
			word := strings.Join(args, " ")
			if err := client.Search(ctx, word); err != nil {
				return nil, "", err
			}
			return SearchData{
				Word: word,
				Sent: true,
				Note: "results are shown on the TV screen",
			}, "search sent; results are shown on the TV screen", nil
		},
	})
}

func registerRefresh(registry *tvbox.Registry) error {
	return registry.RegisterCommand(tvbox.Command{
		Name:    "refresh",
		Usage:   "refresh <home|live|detail|player|category|danmaku|subtitle> [path] [siteKey]",
		Summary: "刷新电视端界面数据",
		Run: func(ctx context.Context, client *tvbox.Client, args []string) (any, string, error) {
			if len(args) == 0 {
				return nil, "", &tvbox.InvalidArgumentError{Field: "refresh target", Reason: "usage: refresh <target> [path] [siteKey]"}
			}
			target, err := tvbox.ParseRefreshTarget(args[0])
			if err != nil {
				return nil, "", err
			}
			opts := tvbox.RefreshOptions{}
			if len(args) > 1 {
				opts.Path = args[1]
			}
			if len(args) > 2 {
				opts.SiteKey = args[2]
			}
			response, err := client.Refresh(ctx, target, opts)
			if err != nil {
				return nil, "", err
			}
			data := RefreshData{Target: string(target), Response: response}
			return data, fmt.Sprintf("refresh %s: %s", target, response), nil
		},
	})
}

func registerDanmaku(registry *tvbox.Registry) error {
	return registry.RegisterCommand(tvbox.Command{
		Name:    "danmaku",
		Usage:   "danmaku <text>",
		Summary: "在当前播放会话发弹幕",
		Run: func(ctx context.Context, client *tvbox.Client, args []string) (any, string, error) {
			text := strings.Join(args, " ")
			if err := client.Danmaku(ctx, text); err != nil {
				return nil, "", err
			}
			return DanmakuData{Text: text, Sent: true}, "danmaku sent", nil
		},
	})
}

func registerDoctor(registry *tvbox.Registry) error {
	return registry.RegisterCommand(tvbox.Command{
		Name:    "doctor",
		Usage:   "doctor",
		Aliases: []string{"caps", "capabilities"},
		Summary: "探测端口、版本和能力矩阵",
		Run: func(ctx context.Context, client *tvbox.Client, _ []string) (any, string, error) {
			port, err := client.Discover(ctx)
			if err != nil {
				return nil, "", err
			}
			version, err := client.VersionInfo(ctx)
			if err != nil {
				return nil, "", err
			}
			capabilities, err := client.Capabilities(ctx)
			if err != nil {
				return nil, "", err
			}
			output := newDoctorData(client.Host(), port, version, capabilities)
			return output, formatDoctor(output), nil
		},
	})
}

func registerSelfVersion(registry *tvbox.Registry) error {
	return registry.RegisterCommand(tvbox.Command{
		Name:    "self-version",
		Aliases: []string{"cli-version"},
		Usage:   "self-version",
		Summary: "显示 tvctl 自身版本",
		Local:   true,
		Run: func(_ context.Context, _ *tvbox.Client, _ []string) (any, string, error) {
			data := newSelfVersionData()
			return data, formatSelfVersion(data), nil
		},
	})
}

func formatSelfVersion(data SelfVersionData) string {
	return fmt.Sprintf(
		"tvctl %s (schema %s, %s, %s/%s)",
		data.CLIVersion, data.SchemaVersion, data.GoVersion, data.GOOS, data.GOARCH,
	)
}

func registerUpdate(registry *tvbox.Registry) error {
	return registry.RegisterCommand(tvbox.Command{
		Name:    "update",
		Usage:   "update [--check] [--force]",
		Summary: "从 GitHub Release 检查并安装最新版",
		Local:   true,
		Run: func(ctx context.Context, _ *tvbox.Client, args []string) (any, string, error) {
			return runUpdate(ctx, args)
		},
	})
}

func registerVersion(registry *tvbox.Registry) error {
	return registry.RegisterCommand(tvbox.Command{
		Name:    "version",
		Usage:   "version",
		Summary: "显示探测到的 App 版本与端口",
		Run: func(ctx context.Context, client *tvbox.Client, _ []string) (any, string, error) {
			port, err := client.Discover(ctx)
			if err != nil {
				return nil, "", err
			}
			version, err := client.VersionInfo(ctx)
			if err != nil {
				return nil, "", err
			}
			output := newVersionData(client.Host(), port, version)
			return output, fmt.Sprintf("port %d, version %s (source: %s)", port, output.AppVersion, output.VersionSource), nil
		},
	})
}

func controlSummary(action tvbox.ControlAction) string {
	switch action {
	case tvbox.ActionPlay:
		return "继续播放（发送后校验状态）"
	case tvbox.ActionPause:
		return "暂停（发送后校验状态与进度）"
	case tvbox.ActionStop:
		return "停止播放（发送后校验会话消失）"
	case tvbox.ActionPrev:
		return "上一集（校验 URL/集名变化）"
	case tvbox.ActionNext:
		return "下一集（校验 URL/集名变化）"
	case tvbox.ActionRepeat:
		return "切换循环模式（发送即返回，无快照可校验）"
	case tvbox.ActionReplay:
		return "重播（校验进度/URL 变化）"
	default:
		return string(action)
	}
}

func formatSession(session *tvbox.Session) string {
	if session == nil {
		return "no playback session"
	}
	parts := []string{
		fmt.Sprintf("%s %s / %s", session.State, formatDurationMs(session.PositionMs), formatDurationMs(session.DurationMs)),
	}
	if session.Title != "" {
		parts = append(parts, session.Title)
	}
	if session.Episode != "" {
		parts = append(parts, session.Episode)
	}
	return strings.Join(parts, "  ")
}

func formatControl(result *tvbox.ControlResult) string {
	if result == nil {
		return ""
	}
	switch {
	case result.Verified:
		return fmt.Sprintf("%s: verified (%s)", result.Action, formatSnapshot(result.After))
	case result.Sent:
		note := result.Note
		if note == "" {
			note = "not verified"
		}
		return fmt.Sprintf("%s: sent (%s)", result.Action, note)
	default:
		return string(result.Action)
	}
}

func formatSnapshot(session *tvbox.Session) string {
	if session == nil {
		return "no session"
	}
	return fmt.Sprintf("%s %s / %s", session.State, formatDurationMs(session.PositionMs), formatDurationMs(session.DurationMs))
}

func formatDurationMs(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	totalSeconds := ms / 1000
	hours := totalSeconds / 3600
	minutes := (totalSeconds % 3600) / 60
	seconds := totalSeconds % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	}
	return fmt.Sprintf("%d:%02d", minutes, seconds)
}

func formatDoctor(output DoctorData) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "host\t%s:%d\n", output.Host, output.Port)
	fmt.Fprintf(&builder, "version\t%s (source: %s)\n", output.AppVersion, output.VersionSource)

	writer := tabwriter.NewWriter(&builder, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "capability\tsupported\tadapter / reason")
	for _, capability := range output.Capabilities {
		detail := capability.Adapter
		if !capability.Supported {
			detail = capability.Reason
		}
		if detail == "" {
			detail = "-"
		}
		supported := "no"
		if capability.Supported {
			supported = "yes"
		}
		fmt.Fprintf(writer, "%s\t%s\t%s\n", capability.Name, supported, detail)
	}
	writer.Flush()
	return strings.TrimRight(builder.String(), "\n")
}
