package cli

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

const (
	updateOwner = "dezhishen"
	updateRepo  = "tvbox-cli"

	defaultAPIBase      = "https://api.github.com"
	defaultDownloadHost = "github.com"

	maxReleaseBytes  = 8 << 20
	maxChecksumBytes = 1 << 20
	maxDownloadBytes = 200 << 20

	defaultUpdateChannel = "stable"
	updateChannelStable  = "stable"
	updateChannelPreview = "preview"
)

type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"`
}

type releaseInfo struct {
	TagName    string         `json:"tag_name"`
	HTMLURL    string         `json:"html_url"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Assets     []releaseAsset `json:"assets"`
}

type updater struct {
	owner          string
	repo           string
	apiBase        string
	downloadHost   string
	currentVersion string
	goos           string
	goarch         string
	token          string
	client         *http.Client
	executable     func() (string, error)
	allowHTTP      bool
	channel        string
}

func newUpdater() *updater {
	return &updater{
		owner:          updateOwner,
		repo:           updateRepo,
		apiBase:        defaultAPIBase,
		downloadHost:   defaultDownloadHost,
		currentVersion: CLIVersion,
		goos:           runtime.GOOS,
		goarch:         runtime.GOARCH,
		token:          strings.TrimSpace(os.Getenv("GITHUB_TOKEN")),
		client:         &http.Client{Timeout: 60 * time.Second},
		executable:     os.Executable,
		channel:        defaultUpdateChannel,
	}
}

func runUpdate(ctx context.Context, args []string) (any, string, error) {
	u := newUpdater()
	if channel := settingsFromContext(ctx).UpdateChannel; channel != "" {
		u.channel = channel
	}
	return runUpdateWith(ctx, args, u)
}

func runUpdateWith(ctx context.Context, args []string, u *updater) (any, string, error) {
	check, force, channel, err := parseUpdateArgs(args)
	if err != nil {
		return nil, "", err
	}
	if channel == "" {
		channel = u.channel
	}
	if channel == "" {
		channel = defaultUpdateChannel
	}
	u.channel = channel

	release, err := u.latest(ctx)
	if err != nil {
		return nil, "", err
	}
	latestVersion := normalizeVersion(release.TagName)
	currentVersion := normalizeVersion(u.currentVersion)

	data := UpdateData{
		CurrentVersion: currentVersion,
		LatestVersion:  latestVersion,
		Channel:        channel,
		ReleaseURL:     release.HTMLURL,
	}

	if compareVersions(latestVersion, currentVersion) <= 0 {
		data.UpToDate = true
		if check || !force {
			return data, fmt.Sprintf("up to date: %s", currentVersion), nil
		}
		// --force reinstalls the same version.
	}

	if check {
		return data, fmt.Sprintf(
			"update available: %s -> %s (%s)",
			currentVersion, latestVersion, release.HTMLURL,
		), nil
	}

	asset, err := u.assetFor(release)
	if err != nil {
		return nil, "", err
	}
	checksum, err := u.checksumFor(ctx, release, asset)
	if err != nil {
		return nil, "", err
	}
	note, err := u.install(ctx, asset, checksum)
	if err != nil {
		return nil, "", err
	}

	data.Updated = true
	data.Asset = asset.Name
	data.Note = note
	text := fmt.Sprintf("updated: %s -> %s (%s)", currentVersion, latestVersion, asset.Name)
	if note != "" {
		text += "; " + note
	}
	return data, text, nil
}

func parseUpdateArgs(args []string) (check, force bool, channel string, err error) {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--check" || arg == "-check":
			check = true
		case arg == "--force" || arg == "-force" || arg == "-f":
			force = true
		case arg == "--preview":
			channel = updateChannelPreview
		case arg == "--stable":
			channel = updateChannelStable
		case arg == "--channel" || arg == "-channel":
			value, err := nextCommandArg(args, &index, arg)
			if err != nil {
				return false, false, "", err
			}
			channel, err = parseUpdateChannel(value)
			if err != nil {
				return false, false, "", err
			}
		case strings.HasPrefix(arg, "--channel="):
			channel, err = parseUpdateChannel(strings.TrimPrefix(arg, "--channel="))
			if err != nil {
				return false, false, "", err
			}
		case arg == "-h" || arg == "--help":
			return false, false, "", &tvbox.InvalidArgumentError{
				Field:  "update",
				Reason: "usage: update [--check] [--force] [--channel stable|preview]",
			}
		default:
			return false, false, "", &tvbox.InvalidArgumentError{
				Field:  "update argument",
				Value:  arg,
				Reason: "unknown option (usage: update [--check] [--force] [--channel stable|preview])",
			}
		}
	}
	return check, force, channel, nil
}

func parseUpdateChannel(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", updateChannelStable:
		return updateChannelStable, nil
	case updateChannelPreview, "pre-release", "prerelease", "rc", "beta":
		return updateChannelPreview, nil
	default:
		return "", &tvbox.InvalidArgumentError{
			Field:   "channel",
			Value:   raw,
			Allowed: []string{updateChannelStable, updateChannelPreview},
		}
	}
}

func (u *updater) latest(ctx context.Context) (releaseInfo, error) {
	if u.channel == updateChannelPreview {
		return u.latestPreview(ctx)
	}
	endpoint := strings.TrimRight(u.apiBase, "/") +
		"/repos/" + url.PathEscape(u.owner) + "/" + url.PathEscape(u.repo) + "/releases/latest"
	var release releaseInfo
	if err := u.getJSON(ctx, endpoint, "check latest release", &release); err != nil {
		return releaseInfo{}, err
	}
	return u.finishRelease(release)
}

func (u *updater) latestPreview(ctx context.Context) (releaseInfo, error) {
	endpoint := strings.TrimRight(u.apiBase, "/") +
		"/repos/" + url.PathEscape(u.owner) + "/" + url.PathEscape(u.repo) + "/releases?per_page=100"
	var releases []releaseInfo
	if err := u.getJSON(ctx, endpoint, "check preview releases", &releases); err != nil {
		return releaseInfo{}, err
	}
	candidates := make([]releaseInfo, 0, len(releases))
	for _, release := range releases {
		if release.Draft || strings.TrimSpace(release.TagName) == "" {
			continue
		}
		if len(release.Assets) == 0 {
			continue
		}
		normalized, err := u.finishRelease(release)
		if err != nil {
			continue
		}
		candidates = append(candidates, normalized)
	}
	if len(candidates) == 0 {
		return releaseInfo{}, &tvbox.UpdateError{
			Op:  "check preview releases",
			Err: errors.New("no published releases with assets found"),
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return compareVersions(candidates[i].TagName, candidates[j].TagName) > 0
	})
	return candidates[0], nil
}

func (u *updater) finishRelease(release releaseInfo) (releaseInfo, error) {
	if strings.TrimSpace(release.TagName) == "" {
		return releaseInfo{}, &tvbox.UpdateError{Op: "check release", Err: errors.New("release has no tag_name")}
	}
	if release.HTMLURL == "" {
		release.HTMLURL = fmt.Sprintf(
			"https://github.com/%s/%s/releases/tag/%s",
			u.owner, u.repo, url.PathEscape(release.TagName),
		)
	}
	return release, nil
}

func (u *updater) getJSON(ctx context.Context, endpoint, op string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return &tvbox.UpdateError{Op: op, Err: err}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "tvctl/"+u.currentVersion)
	if u.token != "" {
		req.Header.Set("Authorization", "Bearer "+u.token)
	}

	resp, err := u.client.Do(req)
	if err != nil {
		return &tvbox.UpdateError{Op: op, Err: err}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseBytes))
	if err != nil {
		return &tvbox.UpdateError{Op: op, Err: err}
	}
	if resp.StatusCode != http.StatusOK {
		return &tvbox.UpdateError{
			Op:  op,
			Err: fmt.Errorf("github api status %d: %s", resp.StatusCode, truncate(string(body), 300)),
		}
	}
	if err := json.Unmarshal(body, target); err != nil {
		return &tvbox.UpdateError{Op: op, Err: err}
	}
	return nil
}

func (u *updater) assetFor(release releaseInfo) (releaseAsset, error) {
	candidates := assetCandidates(u.goos, u.goarch)
	for _, candidate := range candidates {
		for _, asset := range release.Assets {
			if asset.Name == candidate {
				return asset, nil
			}
		}
	}
	return releaseAsset{}, &tvbox.UpdateError{
		Op: "select asset",
		Err: fmt.Errorf(
			"release %s has no asset for %s/%s (looked for %s)",
			release.TagName, u.goos, u.goarch, strings.Join(candidates, ", "),
		),
	}
}

func (u *updater) checksumFor(ctx context.Context, release releaseInfo, asset releaseAsset) (string, error) {
	if len(asset.Digest) > len("sha256:") && strings.EqualFold(asset.Digest[:len("sha256:")], "sha256:") {
		return strings.TrimSpace(asset.Digest[len("sha256:"):]), nil
	}

	var checksums *releaseAsset
	for index := range release.Assets {
		if release.Assets[index].Name == "checksums.txt" {
			checksums = &release.Assets[index]
			break
		}
	}
	if checksums == nil {
		return "", &tvbox.UpdateError{
			Op:  "checksum",
			Err: errors.New("release is missing checksums.txt (refusing unverified install)"),
		}
	}

	body, err := u.downloadBytes(ctx, *checksums, maxChecksumBytes)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if name == asset.Name {
			return fields[0], nil
		}
	}
	return "", &tvbox.UpdateError{
		Op:  "checksum",
		Err: fmt.Errorf("checksums.txt has no entry for %s", asset.Name),
	}
}

func (u *updater) install(ctx context.Context, asset releaseAsset, expectedChecksum string) (string, error) {
	expectedChecksum = strings.TrimSpace(expectedChecksum)
	if _, err := hex.DecodeString(expectedChecksum); err != nil || len(expectedChecksum) != sha256.Size*2 {
		return "", &tvbox.UpdateError{Op: "checksum", Err: fmt.Errorf("invalid sha256 checksum %q", expectedChecksum)}
	}

	executable, err := u.executable()
	if err != nil {
		return "", &tvbox.UpdateError{Op: "locate executable", Err: err}
	}
	if resolved, err := filepath.EvalSymlinks(executable); err == nil {
		executable = resolved
	}

	mode := os.FileMode(0o755)
	if info, err := os.Stat(executable); err == nil {
		mode = info.Mode().Perm()
	}

	archive, err := os.CreateTemp("", "tvctl-download-*")
	if err != nil {
		return "", &tvbox.UpdateError{Op: "create temporary archive", Err: err}
	}
	archivePath := archive.Name()
	defer os.Remove(archivePath)

	actual, err := u.downloadToFile(ctx, asset, archive)
	if err != nil {
		_ = archive.Close()
		return "", err
	}
	if err := archive.Close(); err != nil {
		return "", &tvbox.UpdateError{Op: "close download", Err: err}
	}
	if !strings.EqualFold(actual, expectedChecksum) {
		return "", &tvbox.UpdateError{
			Op:  "checksum",
			Err: fmt.Errorf("sha256 mismatch: got %s, want %s", actual, expectedChecksum),
		}
	}

	binary, err := os.CreateTemp(filepath.Dir(executable), ".tvctl-update-*")
	if err != nil {
		return "", &tvbox.UpdateError{Op: "create temporary binary", Err: err}
	}
	binaryPath := binary.Name()
	cleanup := func() { _ = os.Remove(binaryPath) }

	if err := extractBinary(archivePath, asset.Name, binary); err != nil {
		_ = binary.Close()
		cleanup()
		return "", &tvbox.UpdateError{Op: "extract " + asset.Name, Err: err}
	}
	if err := binary.Sync(); err != nil {
		_ = binary.Close()
		cleanup()
		return "", &tvbox.UpdateError{Op: "flush binary", Err: err}
	}
	if err := binary.Close(); err != nil {
		cleanup()
		return "", &tvbox.UpdateError{Op: "close binary", Err: err}
	}
	if err := os.Chmod(binaryPath, mode); err != nil {
		cleanup()
		return "", &tvbox.UpdateError{Op: "chmod", Err: err}
	}

	target := executable
	note := ""
	if u.goos == "windows" {
		target = executable + ".new"
		_ = os.Remove(target)
		note = "downloaded to " + target + "; replace it after exiting tvctl"
	}
	if err := os.Rename(binaryPath, target); err != nil {
		cleanup()
		return "", &tvbox.UpdateError{Op: "replace executable", Err: err}
	}
	return note, nil
}

func (u *updater) downloadToFile(ctx context.Context, asset releaseAsset, file *os.File) (string, error) {
	body, err := u.openAssetDownload(ctx, asset)
	if err != nil {
		return "", err
	}
	defer body.Close()

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(file, hasher), io.LimitReader(body, maxDownloadBytes+1))
	if err != nil {
		return "", &tvbox.UpdateError{Op: "download " + asset.Name, Err: err}
	}
	if written > maxDownloadBytes {
		return "", &tvbox.UpdateError{Op: "download " + asset.Name, Err: fmt.Errorf("asset exceeds %d bytes", maxDownloadBytes)}
	}
	if err := file.Sync(); err != nil {
		return "", &tvbox.UpdateError{Op: "flush download", Err: err}
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func extractBinary(archivePath, assetName string, dst io.Writer) error {
	lower := strings.ToLower(assetName)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return extractTarGz(archivePath, dst)
	case strings.HasSuffix(lower, ".zip"):
		return extractZip(archivePath, dst)
	default:
		file, err := os.Open(archivePath)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.Copy(dst, file)
		return err
	}
}

func extractTarGz(archivePath string, dst io.Writer) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()

	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gzipReader.Close()

	reader := tar.NewReader(gzipReader)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			continue
		}
		if !isBinaryEntry(header.Name) {
			continue
		}
		_, err = io.Copy(dst, reader)
		return err
	}
	return errors.New("archive does not contain tvctl")
}

func extractZip(archivePath string, dst io.Writer) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer reader.Close()

	for _, file := range reader.File {
		if file.FileInfo().IsDir() || !isBinaryEntry(file.Name) {
			continue
		}
		source, err := file.Open()
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(dst, source)
		closeErr := source.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	return errors.New("archive does not contain tvctl")
}

func isBinaryEntry(name string) bool {
	base := strings.ToLower(path.Base(strings.ReplaceAll(name, "\\", "/")))
	return base == "tvctl" || base == "tvctl.exe"
}

func (u *updater) downloadBytes(ctx context.Context, asset releaseAsset, limit int64) ([]byte, error) {
	body, err := u.openAssetDownload(ctx, asset)
	if err != nil {
		return nil, err
	}
	defer body.Close()

	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, &tvbox.UpdateError{Op: "download " + asset.Name, Err: err}
	}
	if int64(len(data)) > limit {
		return nil, &tvbox.UpdateError{Op: "download " + asset.Name, Err: fmt.Errorf("asset exceeds %d bytes", limit)}
	}
	return data, nil
}

func (u *updater) openAssetDownload(ctx context.Context, asset releaseAsset) (io.ReadCloser, error) {
	if err := u.validateAssetURL(asset.BrowserDownloadURL); err != nil {
		return nil, &tvbox.UpdateError{Op: "download " + asset.Name, Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.BrowserDownloadURL, nil)
	if err != nil {
		return nil, &tvbox.UpdateError{Op: "download " + asset.Name, Err: err}
	}
	req.Header.Set("User-Agent", "tvctl/"+u.currentVersion)
	if u.token != "" {
		req.Header.Set("Authorization", "Bearer "+u.token)
	}

	resp, err := u.client.Do(req)
	if err != nil {
		return nil, &tvbox.UpdateError{Op: "download " + asset.Name, Err: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, &tvbox.UpdateError{
			Op:  "download " + asset.Name,
			Err: fmt.Errorf("status %d: %s", resp.StatusCode, truncate(string(body), 300)),
		}
	}
	return resp.Body, nil
}

func (u *updater) validateAssetURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if parsed.Scheme != "https" && !u.allowHTTP {
		return fmt.Errorf("asset URL must use https: %s", raw)
	}
	if u.downloadHost != "" && parsed.Host != u.downloadHost {
		return fmt.Errorf("asset URL host %q is not %q", parsed.Host, u.downloadHost)
	}
	return nil
}

func assetCandidates(goos, goarch string) []string {
	base := fmt.Sprintf("tvctl_%s_%s", goos, goarch)
	if goos == "windows" {
		return []string{base + ".zip", base + ".tar.gz", base + ".exe", base}
	}
	return []string{base + ".tar.gz", base + ".zip", base}
}

func normalizeVersion(raw string) string {
	version := strings.TrimSpace(raw)
	version = strings.TrimPrefix(version, "v")
	version = strings.TrimPrefix(version, "V")
	if version == "" {
		return "unknown"
	}
	return version
}

func compareVersions(left, right string) int {
	leftVersion, leftOK := parseComparableVersion(left)
	rightVersion, rightOK := parseComparableVersion(right)
	if leftOK && rightOK {
		return leftVersion.compare(rightVersion)
	}

	// Fall back to the tolerant TVBox parser for development versions such as
	// "dev-abcdef" that are not valid semver.
	leftTVBox, leftErr := tvbox.ParseVersion(normalizeVersion(left))
	rightTVBox, rightErr := tvbox.ParseVersion(normalizeVersion(right))
	switch {
	case leftErr == nil && rightErr == nil:
		return leftTVBox.Compare(rightTVBox)
	case leftErr != nil && rightErr == nil:
		return -1
	case leftErr == nil && rightErr != nil:
		return 1
	case left == right:
		return 0
	default:
		return strings.Compare(left, right)
	}
}

type comparableVersion struct {
	parts [3]int
	pre   []string
}

func parseComparableVersion(raw string) (comparableVersion, bool) {
	version := strings.TrimSpace(raw)
	version = strings.TrimPrefix(version, "v")
	version = strings.TrimPrefix(version, "V")
	if version == "" {
		return comparableVersion{}, false
	}
	if index := strings.IndexByte(version, '+'); index >= 0 {
		version = version[:index]
	}
	core := version
	var pre []string
	if index := strings.IndexByte(version, '-'); index >= 0 {
		core = version[:index]
		pre = strings.Split(version[index+1:], ".")
		if core == "" || len(pre) == 0 {
			return comparableVersion{}, false
		}
		for _, part := range pre {
			if part == "" {
				return comparableVersion{}, false
			}
		}
	}
	fields := strings.Split(core, ".")
	if len(fields) == 0 || len(fields) > 3 {
		return comparableVersion{}, false
	}
	var parsed comparableVersion
	for index, field := range fields {
		value, err := strconv.Atoi(field)
		if err != nil || value < 0 {
			return comparableVersion{}, false
		}
		parsed.parts[index] = value
	}
	parsed.pre = pre
	return parsed, true
}

func (v comparableVersion) compare(other comparableVersion) int {
	for index := range v.parts {
		if v.parts[index] != other.parts[index] {
			return signInt(v.parts[index] - other.parts[index])
		}
	}
	switch {
	case len(v.pre) == 0 && len(other.pre) == 0:
		return 0
	case len(v.pre) == 0:
		return 1
	case len(other.pre) == 0:
		return -1
	}
	limit := len(v.pre)
	if len(other.pre) < limit {
		limit = len(other.pre)
	}
	for index := 0; index < limit; index++ {
		left, right := v.pre[index], other.pre[index]
		leftNumber, leftErr := strconv.Atoi(left)
		rightNumber, rightErr := strconv.Atoi(right)
		switch {
		case leftErr == nil && rightErr == nil:
			if leftNumber != rightNumber {
				return signInt(leftNumber - rightNumber)
			}
		case leftErr == nil:
			return -1 // numeric identifiers have lower precedence
		case rightErr == nil:
			return 1
		default:
			if comparison := strings.Compare(left, right); comparison != 0 {
				return comparison
			}
		}
	}
	switch {
	case len(v.pre) == len(other.pre):
		return 0
	case len(v.pre) < len(other.pre):
		return -1
	default:
		return 1
	}
}

func signInt(value int) int {
	switch {
	case value < 0:
		return -1
	case value > 0:
		return 1
	default:
		return 0
	}
}

func truncate(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "..."
}
