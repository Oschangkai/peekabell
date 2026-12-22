package search

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

func LoadConfig() (*Config, error) {
	f, err := os.Open("config.yaml")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	c, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	c.source = info
	return c, nil
}

// Render decoded values so names retain their Unicode characters and
// configuration comments stay private.
func writeRules(out *strings.Builder, node *yaml.Node, indent string) {
	if node.Kind == yaml.AliasNode {
		out.WriteString("*" + node.Value + "\n")
		return
	}
	if node.Kind == yaml.ScalarNode {
		out.WriteString(node.Value + "\n")
		return
	}
	for i := 0; i < len(node.Content); i++ {
		label := "-"
		if node.Kind == yaml.MappingNode {
			label = node.Content[i].Value + ":"
			i++
		}
		child := node.Content[i]
		out.WriteString(indent + label)
		if child.Kind == yaml.MappingNode || child.Kind == yaml.SequenceNode {
			out.WriteByte('\n')
		} else {
			out.WriteByte(' ')
		}
		writeRules(out, child, indent+"  ")
	}
}

// Copy only nodes on the edited path. Published snapshots share the unchanged
// search tree and compiled plans, and remain valid for scans in progress.
func patchNode(n *yaml.Node, path string, value any) (*yaml.Node, error) {
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return nil, errors.New("無法修改共用 YAML 節點")
	}
	updated := *n
	if path == "" {
		if err := updated.Encode(value); err != nil {
			return nil, err
		}
		return &updated, nil
	}
	if n.Kind != yaml.MappingNode {
		return nil, errors.New("設定須為 YAML 對應表")
	}
	updated.Content = slices.Clone(n.Content)
	key, rest, _ := strings.Cut(path, ".")
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			child, err := patchNode(n.Content[i+1], rest, value)
			if err != nil {
				return nil, err
			}
			updated.Content[i+1] = child
			return &updated, nil
		}
	}
	child, err := patchNode(&yaml.Node{Kind: yaml.MappingNode}, rest, value)
	if err != nil {
		return nil, err
	}
	updated.Content = append(updated.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, child)
	return &updated, nil
}

// Change validates the only four settings editable from Telegram. None
// affects compiled searches. Publish the new snapshot only after rename.
func (c *Config) Change(key string, value any) (*Config, error) {
	next := *c
	var ok bool
	switch key {
	case "verbose":
		next.Verbose, ok = value.(bool)
	case "telegram.chat_id":
		next.Telegram.Chat, ok = value.(int64)
	case "telegram.format":
		next.Telegram.Format, ok = value.(string)
		ok = ok && slices.Contains(Formats, next.Telegram.Format)
	case "schedule":
		next.Schedule, ok = value.(string)
		next.Timer = nil
		if ok && next.Schedule != DefaultSchedule {
			timer, err := ParseSchedule(next.Schedule)
			if err != nil || timer.Next(time.Now().In(c.Zone)).IsZero() {
				return nil, errors.New("schedule 無效")
			}
			next.Timer = timer
		}
	}
	if !ok || c.document == nil {
		return nil, errors.New("無效的設定變更")
	}
	root, err := patchNode(c.document.Content[0], key, value)
	if err != nil {
		return nil, err
	}
	doc := *c.document
	doc.Content = []*yaml.Node{root}
	next.document = &doc
	next.Raw, err = yaml.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(".", ".config-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(next.Raw)
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	next.source, err = os.Stat(f.Name())
	if err != nil {
		return nil, err
	}
	disk, err := os.Stat("config.yaml")
	if err != nil || c.source == nil || !os.SameFile(c.source, disk) || disk.Size() != c.source.Size() || !disk.ModTime().Equal(c.source.ModTime()) {
		return nil, errors.New("設定已變更，請重新啟動")
	}
	if err = os.Rename(f.Name(), "config.yaml"); err != nil {
		return nil, err
	}
	return &next, nil
}
