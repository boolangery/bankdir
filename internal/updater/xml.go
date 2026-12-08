package updater

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
)

// node is an element of an XML document.
type node struct {
	Name     string
	Text     string
	Children []*node
}

// parseXML reads an XML document leniently into a tree of nodes.
func parseXML(data []byte) (*node, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	dec.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) {
		if strings.EqualFold(charset, "windows-1257") || strings.EqualFold(charset, "iso-8859-1") {
			b, err := io.ReadAll(input)
			return strings.NewReader(Latin1(b)), err
		}
		return input, nil
	}
	root := &node{}
	stack := []*node{root}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return root, nil
		}
		if err != nil {
			return nil, err
		}
		top := stack[len(stack)-1]
		switch t := tok.(type) {
		case xml.StartElement:
			n := &node{Name: t.Name.Local}
			top.Children = append(top.Children, n)
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			top.Text += string(t)
		}
	}
}

// findAll returns the descendants named name, in document order.
func (n *node) findAll(name string) []*node {
	var out []*node
	for _, c := range n.Children {
		if c.Name == name {
			out = append(out, c)
		}
		out = append(out, c.findAll(name)...)
	}
	return out
}

// find returns the first descendant named name.
func (n *node) find(name string) *node {
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
		if f := c.find(name); f != nil {
			return f
		}
	}
	return nil
}

// text returns the text of the element and its descendants.
func (n *node) text() string {
	var b strings.Builder
	b.WriteString(n.Text)
	for _, c := range n.Children {
		b.WriteString(c.text())
	}
	return strings.TrimSpace(b.String())
}
