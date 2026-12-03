package updater

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	schwifty "github.com/example/schwifty-go"
)

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }

// anyString formats a JSON scalar: numbers without a decimal point if integral.
func anyString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	}
	return fmt.Sprint(v)
}

func readInput(path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(os.Stdin)
	}
	return os.ReadFile(path)
}

func validBIC(bic string) bool { return schwifty.NewBICUnchecked(bic).Validate() == nil }

// sortBanks orders banks by bank code and BIC, the order of the generated files.
func sortBanks(banks []Bank) {
	sort.SliceStable(banks, func(i, j int) bool {
		if banks[i].Code != banks[j].Code {
			return banks[i].Code < banks[j].Code
		}
		return banks[i].BIC < banks[j].BIC
	})
}

// node is an element of an XML document.
type node struct {
	Name     string
	Text     string
	Children []*node
}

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

// parseLT reads the participants and branches of the Lietuvos bankas XML file.
func parseLT(data []byte) ([]Bank, error) {
	root, err := parseXML(data)
	if err != nil {
		return nil, err
	}
	var out []Bank
	for _, p := range root.findAll("participant") {
		bic, pname := p.find("BIC"), p.find("NAME")
		for i, br := range p.findAll("branch") {
			code, name := br.find("FICODE"), br.find("NAME")
			if bic == nil || pname == nil || code == nil || name == nil {
				continue
			}
			out = append(out, Bank{Code: code.text(), BIC: cleanBIC(bic.text()), Name: name.text(), Short: pname.text(), Primary: i == 0})
		}
	}
	return out, MinRecords(len(out), 50, "records")
}
