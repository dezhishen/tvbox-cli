package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

type commandEnv struct {
	Settings    settings
	In          io.Reader
	Out         io.Writer
	Err         io.Writer
	Interactive bool
}

type commandEnvKey struct{}

func withCommandEnv(ctx context.Context, env *commandEnv) context.Context {
	return context.WithValue(ctx, commandEnvKey{}, env)
}

func commandEnvFrom(ctx context.Context) *commandEnv {
	env, _ := ctx.Value(commandEnvKey{}).(*commandEnv)
	return env
}

type globals struct {
	Host           string
	hostSet        bool
	Port           int
	portSet        bool
	Version        string
	versionSet     bool
	Timeout        time.Duration
	timeoutSet     bool
	ConfigPath     string
	configSet      bool
	JSON           bool
	jsonSet        bool
	ShowCLIVersion bool
	Help           bool
}

// Run is the decoupled CLI core: it parses global flags, looks up a registered
// command, and prints standard data. It contains no TVBox protocol logic.
func Run(ctx context.Context, args []string, registry *tvbox.Registry, stdout, stderr io.Writer) int {
	return RunWithInput(ctx, args, registry, os.Stdin, stdout, stderr)
}

// RunWithInput is Run with an explicit stdin, used by tests and embedders.
func RunWithInput(ctx context.Context, args []string, registry *tvbox.Registry, stdin io.Reader, stdout, stderr io.Writer) int {
	opts, commandName, commandArgs, err := parseArgs(args)
	if err != nil {
		return fail(stderr, false, "", err)
	}

	if opts.ShowCLIVersion {
		data := newSelfVersionData()
		if opts.JSON {
			if err := writeJSON(stdout, newSuccessEnvelope("self-version", data)); err != nil {
				return fail(stderr, false, "self-version", err)
			}
		} else {
			fmt.Fprintln(stdout, formatSelfVersion(data))
		}
		return 0
	}

	if opts.Help || commandName == "" {
		printHelp(stdout, registry)
		return 0
	}
	if commandName == "help" {
		if len(commandArgs) == 0 {
			printHelp(stdout, registry)
			return 0
		}
		command, ok := registry.LookupCommand(commandArgs[0])
		if !ok {
			return fail(stderr, opts.JSON, "help", fmt.Errorf("%w: %s", tvbox.ErrNoCommand, commandArgs[0]))
		}
		fmt.Fprintf(stdout, "usage: tvctl %s\n\n%s\n", command.Usage, command.Summary)
		return 0
	}

	command, ok := registry.LookupCommand(commandName)
	if !ok {
		resolved, configErr := resolveSettings(opts)
		if configErr != nil {
			resolved = settings{JSON: opts.JSON}
		}
		return fail(stderr, resolved.JSON, commandName, fmt.Errorf("%w: %s", tvbox.ErrNoCommand, commandName))
	}

	// Local commands (for example self-update) do not need TVBox config/host.
	resolved := settings{JSON: opts.JSON, ADB: defaultADBConfig()}
	if !command.Local {
		resolved, err = resolveSettings(opts)
		if err != nil {
			return fail(stderr, opts.JSON, commandName, err)
		}
	}

	var client *tvbox.Client
	if !command.Local && !command.NoClient {
		client, err = tvbox.New(tvbox.Options{
			Host:    resolved.Host,
			Port:    resolved.Port,
			Version: resolved.Version,
			Timeout: resolved.Timeout,
		}, registry)
		if err != nil {
			return fail(stderr, resolved.JSON, commandName, err)
		}
	}

	env := &commandEnv{
		Settings:    resolved,
		In:          stdin,
		Out:         stdout,
		Err:         stderr,
		Interactive: isInteractive(stdin),
	}
	data, text, err := command.Run(withCommandEnv(ctx, env), client, commandArgs)
	if err != nil {
		return fail(stderr, resolved.JSON, commandName, err)
	}

	if resolved.JSON {
		if err := writeJSON(stdout, newSuccessEnvelope(commandName, data)); err != nil {
			return fail(stderr, false, commandName, err)
		}
		return 0
	}

	if strings.TrimSpace(text) == "" {
		text = "ok"
	}
	fmt.Fprintln(stdout, text)
	return 0
}

func parseArgs(args []string) (globals, string, []string, error) {
	opts := globals{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			return opts, arg, args[i+1:], nil
		}

		name, inline, hasInline := splitFlag(arg)
		switch name {
		case "-json", "--json":
			value := true
			if hasInline {
				parsed, err := strconv.ParseBool(inline)
				if err != nil {
					return opts, "", nil, &tvbox.InvalidArgumentError{Field: "json", Value: inline, Reason: "must be true or false"}
				}
				value = parsed
			}
			opts.JSON = value
			opts.jsonSet = true
		case "-V", "--cli-version":
			opts.ShowCLIVersion = true
		case "-h", "-help", "--help":
			opts.Help = true
		case "-c", "-config", "--config":
			value, err := takeValue(args, &i, inline, hasInline, name)
			if err != nil {
				return opts, "", nil, err
			}
			opts.ConfigPath = value
			opts.configSet = true
		case "-host", "--host":
			value, err := takeValue(args, &i, inline, hasInline, name)
			if err != nil {
				return opts, "", nil, err
			}
			opts.Host = value
			opts.hostSet = true
		case "-port", "--port":
			value, err := takeValue(args, &i, inline, hasInline, name)
			if err != nil {
				return opts, "", nil, err
			}
			port, err := strconv.Atoi(value)
			if err != nil {
				return opts, "", nil, &tvbox.InvalidArgumentError{Field: "port", Value: value, Reason: "not a number"}
			}
			opts.Port = port
			opts.portSet = true
		case "-version", "--version":
			value, err := takeValue(args, &i, inline, hasInline, name)
			if err != nil {
				return opts, "", nil, err
			}
			opts.Version = value
			opts.versionSet = true
		case "-timeout", "--timeout":
			value, err := takeValue(args, &i, inline, hasInline, name)
			if err != nil {
				return opts, "", nil, err
			}
			timeout, err := time.ParseDuration(value)
			if err != nil {
				return opts, "", nil, &tvbox.InvalidArgumentError{Field: "timeout", Value: value, Reason: err.Error()}
			}
			opts.Timeout = timeout
			opts.timeoutSet = true
		default:
			return opts, "", nil, &tvbox.InvalidArgumentError{Field: "flag", Value: name, Reason: "unknown option"}
		}
	}
	return opts, "", nil, nil
}

func splitFlag(arg string) (name, value string, hasValue bool) {
	if index := strings.Index(arg, "="); index >= 0 {
		return arg[:index], arg[index+1:], true
	}
	return arg, "", false
}

func takeValue(args []string, index *int, inline string, hasInline bool, name string) (string, error) {
	if hasInline {
		return inline, nil
	}
	*index = *index + 1
	if *index >= len(args) {
		return "", &tvbox.InvalidArgumentError{Field: name, Reason: "missing value"}
	}
	return args[*index], nil
}

func printHelp(w io.Writer, registry *tvbox.Registry) {
	fmt.Fprintln(w, "tvctl — TVBox 远程控制 CLI")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "用法:")
	fmt.Fprintln(w, "  tvctl [options] <command> [args...]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "选项:")
	fmt.Fprintln(w, "  -c, --config PATH  配置文件，默认 $HOME/tvbox-cli/config.yaml")
	fmt.Fprintln(w, "  -host HOST         TVBox 电视 IP（也可用 TVBOX_HOST 环境变量）")
	fmt.Fprintln(w, "  -port PORT         固定端口；默认扫描 9978-9998")
	fmt.Fprintln(w, "  -version VER       强制 App 版本，例如 5.6.3（跳过运行时探测）")
	fmt.Fprintln(w, "  -timeout DUR       请求超时，默认 5s")
	fmt.Fprintln(w, "  -json[=BOOL]       JSON 输出，便于脚本消费（默认 false）")
	fmt.Fprintln(w, "  -V, --cli-version  显示 tvctl 自身版本")
	fmt.Fprintln(w, "  -h, --help         显示帮助")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "配置文件（默认 $HOME/tvbox-cli/config.yaml）键:")
	fmt.Fprintln(w, "  host, port, version, timeout, json")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "命令:")
	for _, command := range registry.Commands() {
		fmt.Fprintf(w, "  %-12s %s\n", command.Name, command.Summary)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "示例:")
	fmt.Fprintln(w, "  tvctl -host 192.168.6.145 status")
	fmt.Fprintln(w, "  tvctl -host 192.168.6.145 pause")
	fmt.Fprintln(w, "  tvctl -c ./config.yaml -json status")
}

func writeJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}

func isInteractive(r io.Reader) bool {
	file, ok := r.(*os.File)
	if !ok {
		return false
	}
	if file.Name() == os.DevNull {
		return false
	}
	info, err := file.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	// /dev/null is a character device, but it is not a terminal.
	if nullInfo, err := os.Stat(os.DevNull); err == nil && os.SameFile(info, nullInfo) {
		return false
	}
	return true
}

func fail(w io.Writer, jsonOutput bool, command string, err error) int {
	if jsonOutput {
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		encoder.SetEscapeHTML(false)
		_ = encoder.Encode(newErrorEnvelope(command, err))
	} else {
		fmt.Fprintf(w, "tvctl: %v\n", err)
	}
	return exitCode(err)
}

func errorCode(err error) string {
	switch {
	case errors.Is(err, tvbox.ErrUnsupported):
		return "unsupported"
	case errors.Is(err, tvbox.ErrPortNotFound):
		return "port_not_found"
	case errors.Is(err, tvbox.ErrConfig):
		return "config"
	case errors.Is(err, tvbox.ErrUpdate):
		return "update"
	case errors.Is(err, tvbox.ErrADB):
		return "adb"
	case errors.Is(err, tvbox.ErrInvalidArgument):
		return "invalid_argument"
	case errors.Is(err, tvbox.ErrVerifyFailed):
		return "verify_failed"
	case errors.Is(err, tvbox.ErrNoSession):
		return "no_session"
	case errors.Is(err, tvbox.ErrTransport):
		return "transport"
	case errors.Is(err, tvbox.ErrNoCommand):
		return "unknown_command"
	case errors.Is(err, tvbox.ErrPluginConflict):
		return "plugin_conflict"
	case errors.Is(err, tvbox.ErrPluginContract):
		return "plugin_contract"
	default:
		return "error"
	}
}

func exitCode(err error) int {
	switch {
	case errors.Is(err, tvbox.ErrInvalidArgument), errors.Is(err, tvbox.ErrNoCommand), errors.Is(err, tvbox.ErrConfig):
		return 2
	case errors.Is(err, tvbox.ErrPortNotFound):
		return 3
	case errors.Is(err, tvbox.ErrUnsupported):
		return 4
	case errors.Is(err, tvbox.ErrVerifyFailed):
		return 5
	case errors.Is(err, tvbox.ErrNoSession):
		return 6
	case errors.Is(err, tvbox.ErrUpdate):
		return 7
	case errors.Is(err, tvbox.ErrADB):
		return 8
	default:
		return 1
	}
}
