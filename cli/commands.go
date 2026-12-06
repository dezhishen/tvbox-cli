package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

// Register injects the built-in CLI commands. Command implementations only
// touch Client and standard data, so the core stays decoupled from protocol.
func Register(registry *tvbox.Registry) error {
	registrations := []func(*tvbox.Registry) error{
		registerStatus,
		registerToggle,
		registerSearch,
		registerPlayResult,
		registerADB,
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
		Usage:   "search <word> [--no-adb]",
		Summary: "让电视端搜索；ADB 可用时返回可播放结果列表",
		Run: func(ctx context.Context, client *tvbox.Client, args []string) (any, string, error) {
			word, noADB, err := parseSearchArgs(args)
			if err != nil {
				return nil, "", err
			}
			if err := client.Search(ctx, word); err != nil {
				return nil, "", err
			}

			data := SearchData{
				Word:    word,
				Sent:    true,
				Mode:    "screen",
				Results: []SearchResultData{},
				Note:    "results are shown on the TV screen",
			}
			if !noADB {
				settings := settingsFromContext(ctx)
				if settings.ADB.Enabled {
					adbClient, status, readyErr := adbReady(ctx, settings)
					if readyErr == nil && status.Connected {
						items, dumpErr := waitDumpResults(ctx, adbClient, settings)
						switch {
						case dumpErr != nil:
							data.Note = "adb dump failed: " + dumpErr.Error() + "; results are shown on the TV screen"
						case len(items) == 0:
							data.Note = "adb found no clickable results; results are shown on the TV screen"
						default:
							data.Mode = "adb"
							data.Results = searchResultData(items)
							data.Note = fmt.Sprintf("found %d selectable results; use `tvctl play-result index <n>`", len(items))
							if err := saveSearchCache(settings, word, items); err != nil {
								data.Note += "; cache write failed: " + err.Error()
							}
						}
					} else if readyErr != nil {
						data.Note = "adb unavailable: " + readyErr.Error() + "; results are shown on the TV screen"
					} else {
						data.Note = "adb not connected: " + status.Note + "; results are shown on the TV screen"
					}
				}
			}

			text := "search sent; " + data.Note
			if len(data.Results) > 0 {
				text += "\n" + formatSearchResultData(data.Results)
			}
			return data, text, nil
		},
	})
}

func parseSearchArgs(args []string) (word string, noADB bool, err error) {
	positional := make([]string, 0, len(args))
	for _, arg := range args {
		switch arg {
		case "--no-adb", "-no-adb":
			noADB = true
		default:
			if strings.HasPrefix(arg, "-") {
				return "", false, &tvbox.InvalidArgumentError{Field: "search argument", Value: arg, Reason: "unknown option"}
			}
			positional = append(positional, arg)
		}
	}
	word = strings.Join(positional, " ")
	if strings.TrimSpace(word) == "" {
		return "", false, &tvbox.InvalidArgumentError{Field: "word", Reason: "usage: search <word> [--no-adb]"}
	}
	return word, noADB, nil
}

func formatSearchResultData(items []SearchResultData) string {
	lines := make([]string, 0, len(items))
	for _, item := range items {
		lines = append(lines, fmt.Sprintf("%2d. %s", item.Index, item.Text))
	}
	return strings.Join(lines, "\n")
}

func settingsFromContext(ctx context.Context) settings {
	if env := commandEnvFrom(ctx); env != nil {
		return env.Settings
	}
	return settings{ADB: defaultADBConfig(), UpdateChannel: defaultUpdateChannel}
}

type playResultMode string

const (
	playResultRowCol  playResultMode = "rowcol"
	playResultKeyword playResultMode = "keyword"
	playResultIndex   playResultMode = "index"
)

type playResultOptions struct {
	mode       playResultMode
	row        int
	col        int
	startRow   int
	startCol   int
	delay      time.Duration
	rightFirst bool
	dryRun     bool
	noADB      bool
	keyword    string
	index      int
	choice     int
}

func registerPlayResult(registry *tvbox.Registry) error {
	return registry.RegisterCommand(tvbox.Command{
		Name:    "play-result",
		Aliases: []string{"select-result"},
		Usage: "play-result <row> <col> | row <row> <col> | keyword <text> | index <n> " +
			"[--choice N] [--delay 200ms] [--start-row 1] [--start-col 1] [--right-first] [--dry-run] [--no-adb]",
		Summary: "选中搜索结果并播放：行列遥控、关键字匹配或序号",
		Run: func(ctx context.Context, client *tvbox.Client, args []string) (any, string, error) {
			opts, err := parsePlayResultArgs(args)
			if err != nil {
				return nil, "", err
			}
			settings := settingsFromContext(ctx)
			switch opts.mode {
			case playResultKeyword:
				return playResultByKeyword(ctx, client, settings, opts)
			case playResultIndex:
				return playResultByIndex(ctx, client, settings, opts)
			default:
				return playResultByRowCol(ctx, client, settings, opts)
			}
		},
	})
}

func playResultByRowCol(ctx context.Context, client *tvbox.Client, settings settings, opts playResultOptions) (any, string, error) {
	keys := buildPlayResultKeys(opts)
	data := PlayResultData{
		Mode:     "rowcol-remote",
		Row:      opts.row,
		Col:      opts.col,
		StartRow: opts.startRow,
		StartCol: opts.startCol,
		Keys:     remoteKeyStrings(keys),
		Results:  []SearchResultData{},
		DryRun:   opts.dryRun,
		DelayMs:  opts.delay.Milliseconds(),
		Note:     "UI focus order dependent; tune --start-row/--start-col/--right-first if needed",
	}

	adbNote := ""
	if settings.ADB.Enabled && !opts.noADB {
		adbClient, status, err := adbReady(ctx, settings)
		if err == nil && status.Connected {
			data.Mode = "rowcol-adb"
			if opts.dryRun {
				return data, formatPlayResult(data), nil
			}
			for index, key := range keys {
				code, ok := adbKeyCode(key)
				if !ok {
					return data, "", &tvbox.InvalidArgumentError{Field: "key", Value: string(key), Reason: "no Android keycode"}
				}
				if err := adbClient.KeyEvent(ctx, code); err != nil {
					return data, "", wrapADB("input keyevent", err)
				}
				if index < len(keys)-1 && opts.delay > 0 {
					if err := waitContext(ctx, opts.delay); err != nil {
						return data, "", err
					}
				}
			}
			data.PressedOK = true
			session, verified, note, err := ensurePlayback(ctx, client, adbClient, settings)
			if err != nil {
				return data, "", err
			}
			data.Verified = verified
			data.Session = newSessionData(session)
			data.Note = note
			return data, formatPlayResult(data), nil
		}
		if err != nil {
			adbNote = "adb unavailable: " + err.Error() + "; "
		} else {
			adbNote = "adb not connected: " + status.Note + "; "
		}
	}

	if opts.dryRun {
		data.Note = adbNote + data.Note
		return data, formatPlayResult(data), nil
	}
	for index, key := range keys {
		if _, err := client.SendKey(ctx, key, tvbox.KeyPress, ""); err != nil {
			return data, "", fmt.Errorf("play-result: send %s: %w", key, err)
		}
		if index < len(keys)-1 && opts.delay > 0 {
			if err := waitContext(ctx, opts.delay); err != nil {
				return data, "", err
			}
		}
	}
	data.PressedOK = true
	data.Note = adbNote + "keys sent through /remote/key; selection depends on TV UI focus"
	return data, formatPlayResult(data), nil
}

func playResultByKeyword(ctx context.Context, client *tvbox.Client, settings settings, opts playResultOptions) (any, string, error) {
	if opts.noADB {
		return nil, "", &tvbox.InvalidArgumentError{Field: "keyword", Reason: "keyword search needs adb; remove --no-adb"}
	}
	if !settings.ADB.Enabled {
		return nil, "", &tvbox.ADBError{Op: "keyword", Err: errors.New("adb is disabled; set adb.enabled: true and run `tvctl adb setup`")}
	}
	items, _, err := searchAndDump(ctx, client, settings, opts.keyword)
	if err != nil {
		return nil, "", err
	}
	if len(items) == 0 {
		return nil, "", &tvbox.ADBError{Op: "keyword", Err: fmt.Errorf("no result page items found for %q", opts.keyword)}
	}
	if err := saveSearchCache(settings, opts.keyword, items); err != nil {
		// The search still succeeded; only index playback is affected.
		_ = err
	}

	candidates := filterSearchItems(items, opts.keyword)
	note := ""
	if len(candidates) == 0 {
		candidates = items
		note = "no title contained the keyword; using all visible results"
	}
	data := PlayResultData{
		Mode:    "keyword-adb",
		Keyword: opts.keyword,
		Keys:    []string{},
		Results: searchResultData(candidates),
		DryRun:  opts.dryRun,
		DelayMs: opts.delay.Milliseconds(),
		Note:    note,
	}
	selected, needsChoice, err := chooseItem(ctx, candidates, opts.choice)
	if err != nil {
		return data, "", err
	}
	if needsChoice {
		data.NeedsChoice = true
		data.Note = fmt.Sprintf("found %d matching results; rerun with --choice 1-%d or use `play-result index <n>`", len(candidates), len(candidates))
		return data, fmt.Sprintf("play-result keyword=%q needs choice (%d results)", opts.keyword, len(candidates)), nil
	}
	data.Index = selected.Index
	data.Selected = resultData(selected)
	if opts.dryRun {
		if data.Note == "" {
			data.Note = "dry-run: would tap the selected result"
		}
		return data, formatPlayResult(data), nil
	}

	adbClient, _, err := adbReady(ctx, settings)
	if err != nil {
		return data, "", wrapADB("ready", err)
	}
	if err := adbClient.Tap(ctx, selected.Bounds); err != nil {
		return data, "", wrapADB("tap result", err)
	}
	if err := waitContext(ctx, settings.ADB.Wait); err != nil {
		return data, "", err
	}
	data.PressedOK = true
	session, verified, playNote, err := ensurePlayback(ctx, client, adbClient, settings)
	if err != nil {
		return data, "", err
	}
	data.Verified = verified
	data.Session = newSessionData(session)
	data.Note = joinNotes(note, playNote)
	return data, formatPlayResult(data), nil
}

func playResultByIndex(ctx context.Context, client *tvbox.Client, settings settings, opts playResultOptions) (any, string, error) {
	if opts.noADB {
		return nil, "", &tvbox.InvalidArgumentError{Field: "index", Reason: "index playback needs adb; remove --no-adb"}
	}
	if !settings.ADB.Enabled {
		return nil, "", &tvbox.ADBError{Op: "index", Err: errors.New("adb is disabled; set adb.enabled: true and run `tvctl adb setup`")}
	}
	adbClient, adbStatus, adbErr := adbReady(ctx, settings)
	if adbErr != nil {
		return nil, "", wrapADB("ready", adbErr)
	}
	if !adbStatus.Connected {
		return nil, "", wrapADB("ready", errors.New("no connected device"))
	}
	cache, err := loadSearchCache(settings)
	if err != nil {
		return nil, "", &tvbox.ADBError{Op: "index", Err: fmt.Errorf("no usable cached search: %w; run `tvctl search <word>` first", err)}
	}

	items := make([]searchItem, 0, len(cache.Results))
	for _, result := range cache.Results {
		items = append(items, searchItem{Index: result.Index, Text: result.Text, Bounds: result.Bounds})
	}
	if fresh, _, dumpErr := searchAndDump(ctx, client, settings, cache.Word); dumpErr == nil && len(fresh) > 0 {
		items = fresh
		_ = saveSearchCache(settings, cache.Word, items)
	}
	if opts.index < 1 || opts.index > len(items) {
		data := PlayResultData{
			Mode:    "index-adb",
			Keyword: cache.Word,
			Index:   opts.index,
			Keys:    []string{},
			Results: searchResultData(items),
			DryRun:  opts.dryRun,
			Note:    fmt.Sprintf("index must be 1-%d", len(items)),
		}
		return data, "", &tvbox.InvalidArgumentError{Field: "index", Value: strconv.Itoa(opts.index), Reason: data.Note}
	}
	selected := items[opts.index-1]
	data := PlayResultData{
		Mode:     "index-adb",
		Keyword:  cache.Word,
		Index:    selected.Index,
		Keys:     []string{},
		Selected: resultData(selected),
		Results:  searchResultData(items),
		DryRun:   opts.dryRun,
		DelayMs:  opts.delay.Milliseconds(),
	}
	if opts.dryRun {
		data.Note = "dry-run: would tap the selected result"
		return data, formatPlayResult(data), nil
	}

	if err := adbClient.Tap(ctx, selected.Bounds); err != nil {
		return data, "", wrapADB("tap result", err)
	}
	if err := waitContext(ctx, settings.ADB.Wait); err != nil {
		return data, "", err
	}
	data.PressedOK = true
	session, verified, playNote, err := ensurePlayback(ctx, client, adbClient, settings)
	if err != nil {
		return data, "", err
	}
	data.Verified = verified
	data.Session = newSessionData(session)
	data.Note = playNote
	return data, formatPlayResult(data), nil
}

func parsePlayResultArgs(args []string) (playResultOptions, error) {
	opts := playResultOptions{
		mode:     playResultRowCol,
		startRow: 1,
		startCol: 1,
		delay:    200 * time.Millisecond,
	}
	positional := make([]string, 0, 4)
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch arg {
		case "--right-first":
			opts.rightFirst = true
		case "--down-first":
			opts.rightFirst = false
		case "--dry-run":
			opts.dryRun = true
		case "--no-adb":
			opts.noADB = true
		case "--delay":
			value, err := nextCommandArg(args, &index, arg)
			if err != nil {
				return opts, err
			}
			delay, err := time.ParseDuration(value)
			if err != nil || delay < 0 {
				return opts, &tvbox.InvalidArgumentError{Field: "delay", Value: value, Reason: "must be a non-negative duration"}
			}
			opts.delay = delay
		case "--start-row":
			value, err := nextCommandArg(args, &index, arg)
			if err != nil {
				return opts, err
			}
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return opts, &tvbox.InvalidArgumentError{Field: "start-row", Value: value, Reason: "must be >= 0"}
			}
			opts.startRow = n
		case "--start-col":
			value, err := nextCommandArg(args, &index, arg)
			if err != nil {
				return opts, err
			}
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return opts, &tvbox.InvalidArgumentError{Field: "start-col", Value: value, Reason: "must be >= 0"}
			}
			opts.startCol = n
		case "--choice", "--index":
			value, err := nextCommandArg(args, &index, arg)
			if err != nil {
				return opts, err
			}
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 {
				return opts, &tvbox.InvalidArgumentError{Field: "choice", Value: value, Reason: "must be >= 1"}
			}
			opts.choice = n
		default:
			if strings.HasPrefix(arg, "-") {
				return opts, &tvbox.InvalidArgumentError{Field: "play-result argument", Value: arg, Reason: "unknown option"}
			}
			positional = append(positional, arg)
		}
	}

	if len(positional) == 0 {
		return opts, &tvbox.InvalidArgumentError{Field: "play-result", Reason: playResultUsage()}
	}

	switch positional[0] {
	case "row":
		if len(positional) != 3 {
			return opts, &tvbox.InvalidArgumentError{Field: "row", Reason: "usage: play-result row <row> <col>"}
		}
		row, err := parsePosition(positional[1], "row")
		if err != nil {
			return opts, err
		}
		col, err := parsePosition(positional[2], "col")
		if err != nil {
			return opts, err
		}
		opts.mode, opts.row, opts.col = playResultRowCol, row, col
	case "keyword":
		if len(positional) < 2 {
			return opts, &tvbox.InvalidArgumentError{Field: "keyword", Reason: "usage: play-result keyword <text>"}
		}
		opts.mode = playResultKeyword
		opts.keyword = strings.Join(positional[1:], " ")
	case "index":
		if len(positional) != 2 {
			return opts, &tvbox.InvalidArgumentError{Field: "index", Reason: "usage: play-result index <n>"}
		}
		index, err := parsePositiveInt(positional[1], "index")
		if err != nil {
			return opts, err
		}
		opts.mode, opts.index = playResultIndex, index
	default:
		if len(positional) == 2 {
			row, err := parsePosition(positional[0], "row")
			if err != nil {
				return opts, err
			}
			col, err := parsePosition(positional[1], "col")
			if err != nil {
				return opts, err
			}
			opts.mode, opts.row, opts.col = playResultRowCol, row, col
			break
		}
		if len(positional) == 1 {
			if index, err := strconv.Atoi(positional[0]); err == nil {
				if index < 1 {
					return opts, &tvbox.InvalidArgumentError{Field: "index", Value: positional[0], Reason: "must be >= 1"}
				}
				opts.mode, opts.index = playResultIndex, index
				break
			}
		}
		opts.mode = playResultKeyword
		opts.keyword = strings.Join(positional, " ")
	}

	if opts.mode == playResultKeyword && strings.TrimSpace(opts.keyword) == "" {
		return opts, &tvbox.InvalidArgumentError{Field: "keyword", Reason: "must not be empty"}
	}
	return opts, nil
}

func playResultUsage() string {
	return "usage: play-result <row> <col> | row <row> <col> | keyword <text> | index <n>"
}

func parsePosition(value, field string) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 {
		return 0, &tvbox.InvalidArgumentError{Field: field, Value: value, Reason: "must be >= 1"}
	}
	return n, nil
}

func parsePositiveInt(value, field string) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 {
		return 0, &tvbox.InvalidArgumentError{Field: field, Value: value, Reason: "must be >= 1"}
	}
	return n, nil
}

func nextCommandArg(args []string, index *int, name string) (string, error) {
	*index = *index + 1
	if *index >= len(args) {
		return "", &tvbox.InvalidArgumentError{Field: name, Reason: "missing value"}
	}
	return args[*index], nil
}

func buildPlayResultKeys(opts playResultOptions) []tvbox.RemoteKey {
	keys := make([]tvbox.RemoteKey, 0, opts.row+opts.col+1)
	verticalKey, verticalCount := tvbox.RemoteDown, opts.row-opts.startRow
	if verticalCount < 0 {
		verticalKey, verticalCount = tvbox.RemoteUp, -verticalCount
	}
	horizontalKey, horizontalCount := tvbox.RemoteRight, opts.col-opts.startCol
	if horizontalCount < 0 {
		horizontalKey, horizontalCount = tvbox.RemoteLeft, -horizontalCount
	}
	appendN := func(key tvbox.RemoteKey, count int) {
		for i := 0; i < count; i++ {
			keys = append(keys, key)
		}
	}
	if opts.rightFirst {
		appendN(horizontalKey, horizontalCount)
		appendN(verticalKey, verticalCount)
	} else {
		appendN(verticalKey, verticalCount)
		appendN(horizontalKey, horizontalCount)
	}
	return append(keys, tvbox.RemoteOK)
}

func remoteKeyStrings(keys []tvbox.RemoteKey) []string {
	out := make([]string, len(keys))
	for index, key := range keys {
		out[index] = string(key)
	}
	return out
}

func resultData(item searchItem) *SearchResultData {
	x, y := item.Bounds.Center()
	return &SearchResultData{
		Index:  item.Index,
		Text:   item.Text,
		Bounds: item.Bounds.String(),
		X:      x,
		Y:      y,
	}
}

func joinNotes(parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			out = append(out, part)
		}
	}
	return strings.Join(out, "; ")
}

func formatPlayResult(data PlayResultData) string {
	text := fmt.Sprintf("play-result mode=%s", data.Mode)
	if data.Keyword != "" {
		text += fmt.Sprintf(" keyword=%q", data.Keyword)
	}
	if data.Mode == "rowcol-adb" || data.Mode == "rowcol-remote" {
		text += fmt.Sprintf(" row=%d col=%d keys=%s", data.Row, data.Col, strings.Join(data.Keys, ","))
	}
	if data.Index > 0 {
		text += fmt.Sprintf(" index=%d", data.Index)
	}
	if data.Selected != nil {
		text += " selected=" + strconv.Quote(data.Selected.Text)
	}
	if data.Verified {
		text += " verified=true"
	}
	if data.NeedsChoice {
		text += " needs_choice=true"
	}
	if data.DryRun {
		text += " (dry-run)"
	}
	return text
}

func waitContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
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
		Name:     "update",
		Usage:    "update [--check] [--force] [--channel stable|preview]",
		Summary:  "从 GitHub Release 检查并安装指定通道的最新版",
		NoClient: true,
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
