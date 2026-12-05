package adb

import (
	"encoding/xml"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Bounds is an Android UI rectangle in screen pixels.
type Bounds struct {
	Left   int `json:"left"`
	Top    int `json:"top"`
	Right  int `json:"right"`
	Bottom int `json:"bottom"`
}

func (b Bounds) Valid() bool { return b.Right > b.Left && b.Bottom > b.Top }

func (b Bounds) Width() int  { return b.Right - b.Left }
func (b Bounds) Height() int { return b.Bottom - b.Top }
func (b Bounds) Area() int   { return b.Width() * b.Height() }

// Center returns the tap point of the rectangle.
func (b Bounds) Center() (int, int) {
	return b.Left + b.Width()/2, b.Top + b.Height()/2
}

func (b Bounds) String() string {
	return fmt.Sprintf("[%d,%d][%d,%d]", b.Left, b.Top, b.Right, b.Bottom)
}

// Node is one <node> in a uiautomator dump.
type Node struct {
	XMLName     xml.Name `xml:"node"`
	Text        string   `xml:"text,attr"`
	Description string   `xml:"content-desc,attr"`
	Class       string   `xml:"class,attr"`
	ResourceID  string   `xml:"resource-id,attr"`
	Package     string   `xml:"package,attr"`
	Clickable   string   `xml:"clickable,attr"`
	Enabled     string   `xml:"enabled,attr"`
	Focused     string   `xml:"focused,attr"`
	Selected    string   `xml:"selected,attr"`
	Bounds      string   `xml:"bounds,attr"`
	Children    []Node   `xml:"node"`
}

func (n Node) isClickable() bool { return n.Clickable == "true" }
func (n Node) bounds() Bounds    { parsed, _ := ParseBounds(n.Bounds); return parsed }

// UI is a parsed uiautomator hierarchy.
type UI struct {
	Root   *Node
	Width  int
	Height int
}

// Element is a clickable UI element with its aggregated text.
type Element struct {
	Index     int    `json:"index"`
	Text      string `json:"text"`
	Bounds    Bounds `json:"bounds"`
	Class     string `json:"class,omitempty"`
	Focused   bool   `json:"focused,omitempty"`
	Selected  bool   `json:"selected,omitempty"`
	Clickable bool   `json:"clickable"`
}

// ParseBounds parses uiautomator's "[x1,y1][x2,y2]" format.
func ParseBounds(raw string) (Bounds, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "[") || !strings.HasSuffix(raw, "]") {
		return Bounds{}, fmt.Errorf("adb: invalid bounds %q", raw)
	}
	parts := strings.Split(strings.Trim(raw, "[]"), "][")
	if len(parts) != 2 {
		return Bounds{}, fmt.Errorf("adb: invalid bounds %q", raw)
	}
	leftTop := strings.Split(parts[0], ",")
	rightBottom := strings.Split(parts[1], ",")
	if len(leftTop) != 2 || len(rightBottom) != 2 {
		return Bounds{}, fmt.Errorf("adb: invalid bounds %q", raw)
	}
	values := make([]int, 4)
	for index, raw := range []string{leftTop[0], leftTop[1], rightBottom[0], rightBottom[1]} {
		value, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			return Bounds{}, fmt.Errorf("adb: invalid bounds %q", raw)
		}
		values[index] = value
	}
	return Bounds{Left: values[0], Top: values[1], Right: values[2], Bottom: values[3]}, nil
}

// ParseUI parses `uiautomator dump` XML. The standard root is
// <hierarchy><node .../></hierarchy>; a bare <node> root is also accepted.
type hierarchy struct {
	Node Node `xml:"node"`
}

func ParseUI(data []byte) (*UI, error) {
	var probe struct {
		XMLName xml.Name
	}
	if err := xml.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("adb: parse ui xml: %w", err)
	}
	switch probe.XMLName.Local {
	case "hierarchy":
		var doc hierarchy
		if err := xml.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("adb: parse ui xml: %w", err)
		}
		return newUI(&doc.Node), nil
	case "node":
		var root Node
		if err := xml.Unmarshal(data, &root); err != nil {
			return nil, fmt.Errorf("adb: parse ui xml: %w", err)
		}
		return newUI(&root), nil
	default:
		return nil, fmt.Errorf("adb: unexpected ui xml root %q", probe.XMLName.Local)
	}
}

func newUI(root *Node) *UI {
	ui := &UI{Root: root}
	if bounds, err := ParseBounds(root.Bounds); err == nil {
		ui.Width, ui.Height = bounds.Width(), bounds.Height()
	}
	return ui
}

// Elements returns clickable elements sorted by visual position (top, then
// left). Text is aggregated from descendant nodes, which is how Android TV
// cards usually expose their title/site labels.
func (u *UI) Elements() []Element {
	if u == nil || u.Root == nil {
		return nil
	}
	screenArea := u.Width * u.Height
	elements := make([]Element, 0)
	u.Root.walk(func(node Node) {
		if !node.isClickable() {
			return
		}
		bounds := node.bounds()
		if !bounds.Valid() {
			return
		}
		if screenArea > 0 && bounds.Area() > screenArea*3/4 {
			return
		}
		if bounds.Height() < 20 || bounds.Width() < 40 {
			return
		}
		if u.Height > 0 && (bounds.Bottom < u.Height/20 || bounds.Top > u.Height*19/20) {
			return
		}
		text := collapseText(collectTexts(node, 0))
		if text == "" || isChromeText(text) {
			return
		}
		elements = append(elements, Element{
			Text:      text,
			Bounds:    bounds,
			Class:     node.Class,
			Focused:   node.Focused == "true",
			Selected:  node.Selected == "true",
			Clickable: true,
		})
	})

	sort.SliceStable(elements, func(i, j int) bool {
		if elements[i].Bounds.Top != elements[j].Bounds.Top {
			return elements[i].Bounds.Top < elements[j].Bounds.Top
		}
		return elements[i].Bounds.Left < elements[j].Bounds.Left
	})
	elements = dedupeElements(elements)
	for index := range elements {
		elements[index].Index = index + 1
	}
	return elements
}

// TextElements returns text-bearing nodes even when the app does not mark its
// list rows clickable. Tapping the text bounds still reaches the parent view on
// Android TV, so this is a useful fallback for search result screens.
func (u *UI) TextElements() []Element {
	if u == nil || u.Root == nil {
		return nil
	}
	screenArea := u.Width * u.Height
	elements := make([]Element, 0)
	u.Root.walk(func(node Node) {
		bounds := node.bounds()
		if !bounds.Valid() || bounds.Height() < 12 || bounds.Width() < 24 {
			return
		}
		if screenArea > 0 && bounds.Area() > screenArea*3/4 {
			return
		}
		if u.Height > 0 && (bounds.Bottom < u.Height/20 || bounds.Top > u.Height*19/20) {
			return
		}
		text := collapseText([]string{node.Text, node.Description})
		if text == "" || isChromeText(text) {
			return
		}
		elements = append(elements, Element{
			Text:      text,
			Bounds:    bounds,
			Class:     node.Class,
			Focused:   node.Focused == "true",
			Selected:  node.Selected == "true",
			Clickable: node.isClickable(),
		})
	})
	sort.SliceStable(elements, func(i, j int) bool {
		if elements[i].Bounds.Top != elements[j].Bounds.Top {
			return elements[i].Bounds.Top < elements[j].Bounds.Top
		}
		return elements[i].Bounds.Left < elements[j].Bounds.Left
	})
	elements = dedupeElements(elements)
	for index := range elements {
		elements[index].Index = index + 1
	}
	return elements
}

func (n Node) walk(visit func(Node)) {
	visit(n)
	for _, child := range n.Children {
		child.walk(visit)
	}
}

func collectTexts(node Node, depth int) []string {
	if depth > 6 {
		return nil
	}
	texts := make([]string, 0, 4)
	for _, candidate := range []string{node.Text, node.Description} {
		candidate = strings.TrimSpace(candidate)
		if candidate != "" {
			texts = append(texts, candidate)
		}
	}
	for _, child := range node.Children {
		texts = append(texts, collectTexts(child, depth+1)...)
	}
	return texts
}

func collapseText(parts []string) string {
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		for _, line := range strings.Split(part, "\n") {
			line = strings.Join(strings.Fields(strings.TrimSpace(line)), " ")
			if line == "" {
				continue
			}
			if _, ok := seen[line]; ok {
				continue
			}
			seen[line] = struct{}{}
			out = append(out, line)
		}
	}
	text := strings.Join(out, " / ")
	if len(text) > 300 {
		text = text[:300]
	}
	return text
}

func isChromeText(text string) bool {
	switch strings.TrimSpace(text) {
	case "搜索", "取消", "返回", "首页", "我的", "设置", "直播", "推荐", "影视", "更多", "刷新", "全部", "筛选":
		return true
	}
	return false
}

func dedupeElements(elements []Element) []Element {
	out := make([]Element, 0, len(elements))
	byBounds := make(map[string]int)
	for _, element := range elements {
		key := element.Bounds.String()
		if index, ok := byBounds[key]; ok {
			// Same rectangle: keep the version with more text.
			if len(element.Text) > len(out[index].Text) {
				out[index] = element
			}
			continue
		}
		// Drop a child element that is fully inside an already-added parent
		// with the same text; tap the larger target instead.
		skip := false
		for _, existing := range out {
			if existing.Text == element.Text && contains(existing.Bounds, element.Bounds) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		byBounds[key] = len(out)
		out = append(out, element)
	}
	return out
}

func contains(outer, inner Bounds) bool {
	return outer.Left <= inner.Left && outer.Top <= inner.Top &&
		outer.Right >= inner.Right && outer.Bottom >= inner.Bottom
}

// FindText returns elements whose aggregated text contains keyword
// (case-insensitive, whitespace-tolerant).
func (u *UI) FindText(keyword string) []Element {
	needle := normalizeText(keyword)
	if needle == "" {
		return u.Elements()
	}
	elements := u.Elements()
	matches := make([]Element, 0, len(elements))
	for _, element := range elements {
		if strings.Contains(normalizeText(element.Text), needle) {
			matches = append(matches, element)
		}
	}
	for index := range matches {
		matches[index].Index = index + 1
	}
	return matches
}

func normalizeText(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), ""))
}
