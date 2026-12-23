package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Viewport struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type UINode struct {
	Class       string
	Text        string
	ResourceID  string
	Description string
	Package     string
	Bounds      [4]int
	Clickable   bool
	Scrollable  bool
	Focusable   bool
	Enabled     bool
	Password    bool
	Selected    bool
	Checked     bool
	Children    []*UINode
}

type UIElement struct {
	ID          string `json:"id"`
	Role        string `json:"role"`
	Text        string `json:"text,omitempty"`
	ResourceID  string `json:"resource_id,omitempty"`
	Description string `json:"description,omitempty"`
	Bounds      [4]int `json:"bounds"`
	Clickable   bool   `json:"clickable"`
	Scrollable  bool   `json:"scrollable"`
	Focusable   bool   `json:"focusable"`
	Enabled     bool   `json:"enabled"`
	Sensitive   bool   `json:"sensitive,omitempty"`
}

type PhoneSnapshot struct {
	ID                string             `json:"snapshot_id"`
	DeviceID          string             `json:"device_id"`
	TakenAt           time.Time          `json:"taken_at"`
	Viewport          Viewport           `json:"viewport"`
	Text              string             `json:"text"`
	TextTruncated     bool               `json:"text_truncated"`
	Elements          []UIElement        `json:"elements"`
	ElementsTruncated bool               `json:"elements_truncated"`
	Nodes             map[string]*UINode `json:"-"`
}

var boundsPattern = regexp.MustCompile(`^\[(\d+),(\d+)\]\[(\d+),(\d+)\]$`)

func parseBounds(value string) [4]int {
	match := boundsPattern.FindStringSubmatch(value)
	if len(match) != 5 {
		return [4]int{}
	}
	var bounds [4]int
	for index := range bounds {
		bounds[index], _ = strconv.Atoi(match[index+1])
	}
	return bounds
}

func xmlBool(attrs map[string]string, key string) bool { return attrs[key] == "true" }

func parseHierarchy(data []byte) (*UINode, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var root *UINode
	var stack []*UINode
	for {
		token, err := decoder.Token()
		if err != nil {
			if err.Error() == "EOF" {
				break
			}
			return nil, errorf("snapshot_failed", "invalid UI hierarchy XML: %v", err)
		}
		switch typed := token.(type) {
		case xml.StartElement:
			if typed.Name.Local != "node" {
				continue
			}
			attrs := map[string]string{}
			for _, attr := range typed.Attr {
				attrs[attr.Name.Local] = attr.Value
			}
			node := &UINode{
				Class: attrs["class"], Text: attrs["text"], ResourceID: attrs["resource-id"],
				Description: attrs["content-desc"], Package: attrs["package"], Bounds: parseBounds(attrs["bounds"]),
				Clickable: xmlBool(attrs, "clickable"), Scrollable: xmlBool(attrs, "scrollable"),
				Focusable: xmlBool(attrs, "focusable"), Enabled: attrs["enabled"] != "false",
				Password: xmlBool(attrs, "password"), Selected: xmlBool(attrs, "selected"), Checked: xmlBool(attrs, "checked"),
			}
			if len(stack) == 0 {
				if root != nil {
					return nil, errorf("snapshot_failed", "UI hierarchy has multiple roots")
				}
				root = node
			} else {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, node)
			}
			stack = append(stack, node)
		case xml.EndElement:
			if typed.Name.Local == "node" && len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if root == nil {
		return nil, errorf("snapshot_failed", "UI hierarchy contains no nodes")
	}
	return root, nil
}

func interactive(node *UINode) bool {
	class := strings.ToLower(node.Class)
	return node.Clickable || node.Scrollable || node.Focusable || strings.Contains(class, "edittext") || strings.Contains(class, "button") || strings.Contains(class, "checkbox") || strings.Contains(class, "switch")
}

func nodeRole(node *UINode) string {
	class := strings.ToLower(node.Class)
	switch {
	case strings.Contains(class, "edittext"):
		return "textbox"
	case strings.Contains(class, "button"):
		return "button"
	case strings.Contains(class, "checkbox"):
		return "checkbox"
	case strings.Contains(class, "switch"):
		return "switch"
	case strings.Contains(class, "imagebutton"):
		return "button"
	case node.Scrollable:
		return "scrollable"
	case node.Clickable:
		return "clickable"
	default:
		parts := strings.Split(node.Class, ".")
		return parts[len(parts)-1]
	}
}

func buildSnapshot(id, deviceID string, root *UINode, viewport Viewport, maxElements, maxChars int) *PhoneSnapshot {
	if maxElements <= 0 || maxElements > 500 {
		maxElements = 200
	}
	if maxChars <= 0 || maxChars > 50000 {
		maxChars = 20000
	}
	snapshot := &PhoneSnapshot{ID: id, DeviceID: deviceID, TakenAt: time.Now().UTC(), Viewport: viewport, Nodes: map[string]*UINode{}}
	var outline strings.Builder
	truncated := false
	var walk func(*UINode, int)
	walk = func(node *UINode, depth int) {
		label := cleanText(node.Text, 300)
		if label == "" {
			label = cleanText(node.Description, 300)
		}
		if label != "" || interactive(node) {
			line := fmt.Sprintf("%s%s %q [%d,%d,%d,%d]\n", strings.Repeat("  ", min(depth, 12)), nodeRole(node), label, node.Bounds[0], node.Bounds[1], node.Bounds[2], node.Bounds[3])
			if outline.Len()+len(line) <= maxChars {
				outline.WriteString(line)
			} else {
				truncated = true
			}
		}
		if interactive(node) {
			if len(snapshot.Elements) < maxElements {
				element := UIElement{
					ID: fmt.Sprintf("e%d", len(snapshot.Elements)+1), Role: nodeRole(node),
					Text: cleanText(node.Text, 500), ResourceID: cleanText(node.ResourceID, 300), Description: cleanText(node.Description, 500),
					Bounds: node.Bounds, Clickable: node.Clickable, Scrollable: node.Scrollable,
					Focusable: node.Focusable, Enabled: node.Enabled, Sensitive: node.Password,
				}
				snapshot.Elements = append(snapshot.Elements, element)
				snapshot.Nodes[element.ID] = node
			} else {
				snapshot.ElementsTruncated = true
			}
		}
		for _, child := range node.Children {
			walk(child, depth+1)
		}
	}
	walk(root, 0)
	snapshot.Text = outline.String()
	snapshot.TextTruncated = truncated
	return snapshot
}

func (s *PhoneSnapshot) element(snapshotID, elementID string) (*UINode, error) {
	if s == nil || snapshotID == "" || snapshotID != s.ID {
		return nil, errorf("stale_snapshot", "snapshot changed; call phone_snapshot again")
	}
	node := s.Nodes[elementID]
	if node == nil {
		return nil, errorf("stale_element", "element is not present in this snapshot")
	}
	return node, nil
}

func (s *PhoneSnapshot) compact() map[string]any {
	if s == nil {
		return nil
	}
	return map[string]any{
		"snapshot_id": s.ID, "device_id": s.DeviceID, "taken_at": s.TakenAt,
		"viewport": s.Viewport, "text": s.Text, "text_truncated": s.TextTruncated,
		"elements": s.Elements, "elements_truncated": s.ElementsTruncated,
	}
}
