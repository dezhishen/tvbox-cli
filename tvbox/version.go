package tvbox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Version is a TVBox app version. Known is false when runtime detection could
// not find a version.
type Version struct {
	Major int
	Minor int
	Patch int
	Raw   string
	Known bool
}

// UnknownVersion is used when probing cannot determine the app version. The
// modern adapter intentionally supports it as a safe fallback.
var UnknownVersion = Version{}

var versionParseRE = regexp.MustCompile(`(\d+)(?:\.(\d+))?(?:\.(\d+))?`)

func ParseVersion(raw string) (Version, error) {
	s := strings.TrimSpace(raw)
	matches := versionParseRE.FindStringSubmatch(s)
	if matches == nil {
		return Version{}, fmt.Errorf("cannot parse version %q", raw)
	}
	major, _ := strconv.Atoi(matches[1])
	minor := 0
	patch := 0
	if matches[2] != "" {
		minor, _ = strconv.Atoi(matches[2])
	}
	if matches[3] != "" {
		patch, _ = strconv.Atoi(matches[3])
	}
	return Version{Major: major, Minor: minor, Patch: patch, Raw: s, Known: true}, nil
}

func (v Version) String() string {
	if !v.Known {
		return "unknown"
	}
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

func (v Version) Compare(other Version) int {
	switch {
	case !v.Known && !other.Known:
		return 0
	case !v.Known:
		return -1
	case !other.Known:
		return 1
	case v.Major != other.Major:
		return sign(v.Major - other.Major)
	case v.Minor != other.Minor:
		return sign(v.Minor - other.Minor)
	default:
		return sign(v.Patch - other.Patch)
	}
}

func (v Version) AtLeast(major, minor, patch int) bool {
	if !v.Known {
		return false
	}
	if v.Major != major {
		return v.Major > major
	}
	if v.Minor != minor {
		return v.Minor > minor
	}
	return v.Patch >= patch
}

func (v Version) Before(major, minor, patch int) bool {
	return v.Known && v.Compare(Version{Major: major, Minor: minor, Patch: patch, Known: true}) < 0
}

func (v Version) MarshalJSON() ([]byte, error) {
	return json.Marshal(v.String())
}

func (v *Version) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if strings.EqualFold(raw, "unknown") || raw == "" {
		*v = UnknownVersion
		return nil
	}
	parsed, err := ParseVersion(raw)
	if err != nil {
		return err
	}
	*v = parsed
	return nil
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	default:
		return 0
	}
}

// VersionProbe reads the app version at runtime. Plugins can register more
// probes (for example, a private /version endpoint).
type VersionProbe interface {
	Name() string
	Priority() int
	Probe(ctx context.Context, t *Transport) (Version, bool, error)
}

// HeaderVersionProbe looks for a version in well-known response headers.
type HeaderVersionProbe struct{}

func (HeaderVersionProbe) Name() string  { return "header" }
func (HeaderVersionProbe) Priority() int { return 200 }

func (HeaderVersionProbe) Probe(ctx context.Context, t *Transport) (Version, bool, error) {
	resp, err := t.Do(ctx, http.MethodGet, "/", nil)
	if err != nil {
		return Version{}, false, err
	}
	for _, header := range []string{"X-TVBox-Version", "X-App-Version", "X-Version"} {
		raw := strings.TrimSpace(resp.Header.Get(header))
		if raw == "" {
			continue
		}
		if v, err := ParseVersion(raw); err == nil {
			return v, true, nil
		}
	}
	return Version{}, false, nil
}

var (
	// TVBox is a 5.x line today; prefer the literal pattern to avoid picking up
	// unrelated JS/CSS versions from the web panel.
	versionLiteralRE = regexp.MustCompile(`\b(5\.\d{1,2}\.\d{1,3})\b`)
	versionLabelRE   = regexp.MustCompile(`(?i)\b(?:version|ver|app)[^0-9]{0,24}(\d+\.\d+(?:\.\d+)?)`)
)

// HTMLVersionProbe is a best-effort probe of the web remote panel at GET /.
type HTMLVersionProbe struct{}

func (HTMLVersionProbe) Name() string  { return "html" }
func (HTMLVersionProbe) Priority() int { return 100 }

func (HTMLVersionProbe) Probe(ctx context.Context, t *Transport) (Version, bool, error) {
	resp, err := t.Do(ctx, http.MethodGet, "/", nil)
	if err != nil {
		return Version{}, false, err
	}
	if resp.StatusCode != http.StatusOK {
		return Version{}, false, nil
	}
	body := string(resp.Body)
	for _, re := range []*regexp.Regexp{versionLiteralRE, versionLabelRE} {
		match := re.FindStringSubmatch(body)
		if len(match) < 2 {
			continue
		}
		if v, err := ParseVersion(match[1]); err == nil {
			return v, true, nil
		}
	}
	return Version{}, false, nil
}

func newVersionInfo(v Version, source string) VersionInfo {
	return VersionInfo{Version: v, Source: source, DetectedAt: time.Now()}
}
