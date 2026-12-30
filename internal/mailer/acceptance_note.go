package mailer

import (
	"bytes"
	"encoding/base64"
	"fmt"
	stdhtml "html"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"strings"
	"unicode"

	"github.com/calnode/calnode/internal/uid"
	_ "golang.org/x/image/webp"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	// MaxAcceptanceMarkupBytes bounds the text and formatting in an acceptance note.
	MaxAcceptanceMarkupBytes = 32 << 10
	maxAcceptanceImage       = 2 << 20
	maxAcceptanceImages      = 8
	maxAcceptancePhotos      = 4 << 20
	maxAcceptancePixels      = 25_000_000
	// MaxAcceptanceHTMLBytes includes the markup, the encoded photos and base64 padding.
	MaxAcceptanceHTMLBytes = MaxAcceptanceMarkupBytes + (maxAcceptancePhotos+2)/3*4 + 4*maxAcceptanceImages
)

// SanitizeAcceptanceHTML prepares editor HTML for storage. Only allowlisted
// formatting and local raster images are persisted and returned to the editor.
func SanitizeAcceptanceHTML(raw string) (string, error) {
	note, err := parseAcceptanceNote(raw, false)
	if err != nil {
		return "", err
	}
	return note.markup.String(), nil
}

type acceptanceNote struct {
	markup      strings.Builder
	text        strings.Builder
	attachments []Attachment
	embed       bool
	imageCount  int
	imageBytes  int
	encodedSize int
}

func parseAcceptanceNote(raw string, embed bool) (*acceptanceNote, error) {
	if len(raw) > MaxAcceptanceHTMLBytes {
		return nil, fmt.Errorf("acceptance message is too large")
	}
	context := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(raw), context)
	if err != nil {
		return nil, fmt.Errorf("invalid acceptance message HTML: %w", err)
	}
	note := &acceptanceNote{embed: embed}
	for _, node := range nodes {
		if err := note.write(node); err != nil {
			return nil, err
		}
	}
	// The email rendering adds fixed presentation attributes to stored images.
	if !embed && note.markup.Len()-note.encodedSize > MaxAcceptanceMarkupBytes {
		return nil, fmt.Errorf("acceptance message formatting and text exceed 32 KB")
	}
	if strings.TrimSpace(note.text.String()) == "" && note.imageCount == 0 {
		note.markup.Reset()
	}
	return note, nil
}

func (n *acceptanceNote) write(node *html.Node) error {
	if node.Type == html.TextNode {
		n.markup.WriteString(stdhtml.EscapeString(node.Data))
		n.text.WriteString(node.Data)
		return nil
	}
	if node.Type != html.ElementNode || node.Namespace != "" {
		return nil
	}
	var tag, link string
	var block bool
	switch node.DataAtom {
	case atom.Script, atom.Style, atom.Title, atom.Template, atom.Iframe, atom.Object, atom.Embed, atom.Noscript:
		return nil
	case atom.Br:
		n.markup.WriteString("<br>")
		n.text.WriteByte('\n')
		return nil
	case atom.Img:
		return n.writeImage(node)
	case atom.P, atom.Div, atom.Blockquote, atom.H1, atom.H2, atom.H3, atom.H4, atom.Ul, atom.Ol, atom.Li:
		tag, block = node.Data, true
	case atom.Strong, atom.B, atom.Em, atom.I, atom.U, atom.S, atom.Strike, atom.Del:
		tag = node.Data
	case atom.A:
		link = safeAcceptanceLink(acceptanceAttr(node, "href"))
		if link != "" {
			tag = "a"
		}
	}
	if block {
		n.breakLine()
		if tag == "li" {
			n.text.WriteString("- ")
		}
	}
	if tag != "" {
		n.markup.WriteString("<" + tag)
		if link != "" {
			fmt.Fprintf(&n.markup, ` href="%s"`, stdhtml.EscapeString(link))
		}
		n.markup.WriteByte('>')
	}
	linkStart := n.text.Len()
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if err := n.write(child); err != nil {
			return err
		}
	}
	if link != "" {
		label := strings.TrimSpace(n.text.String()[linkStart:])
		if label == "" {
			n.text.WriteString(link)
		} else if label != link {
			n.text.WriteString(" (" + link + ")")
		}
	}
	if tag != "" {
		n.markup.WriteString("</" + tag + ">")
	}
	if block {
		n.breakLine()
	}
	return nil
}

func (n *acceptanceNote) breakLine() {
	if s := n.text.String(); s != "" && s[len(s)-1] != '\n' {
		n.text.WriteByte('\n')
	}
}

func acceptanceAttr(node *html.Node, key string) string {
	for _, attr := range node.Attr {
		if attr.Namespace == "" && attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func safeAcceptanceLink(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Hostname() != "" {
			return raw
		}
	case "mailto":
		if u.Opaque != "" {
			return raw
		}
	}
	return ""
}

func (n *acceptanceNote) writeImage(node *html.Node) error {
	src := acceptanceAttr(node, "src")
	if !strings.HasPrefix(src, "data:") {
		return nil
	}
	if n.imageCount == maxAcceptanceImages {
		return fmt.Errorf("acceptance message supports up to %d images", maxAcceptanceImages)
	}
	media, encoded, ok := strings.Cut(strings.TrimPrefix(src, "data:"), ",")
	contentType, formatOK := strings.CutSuffix(media, ";base64")
	if !ok || !formatOK {
		return fmt.Errorf("invalid acceptance image data")
	}
	var fileExt string
	switch contentType {
	case "image/jpeg":
		fileExt = "jpeg"
	case "image/png", "image/gif", "image/webp":
		fileExt = strings.TrimPrefix(contentType, "image/")
	default:
		return fmt.Errorf("acceptance images must be JPEG, PNG, GIF, or WebP")
	}
	if len(encoded) > base64.StdEncoding.EncodedLen(maxAcceptanceImage) {
		return fmt.Errorf("acceptance image exceeds 2 MB")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return fmt.Errorf("invalid acceptance image data")
	}
	if len(data) > maxAcceptanceImage {
		return fmt.Errorf("acceptance image exceeds 2 MB")
	}
	if n.imageBytes+len(data) > maxAcceptancePhotos {
		return fmt.Errorf("acceptance images exceed 4 MB combined")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != fileExt || cfg.Width <= 0 || cfg.Height <= 0 {
		return fmt.Errorf("invalid acceptance image data")
	}
	if cfg.Width > maxAcceptancePixels/cfg.Height {
		return fmt.Errorf("acceptance image exceeds 25 megapixels")
	}
	n.imageCount++
	n.imageBytes += len(data)
	alt := strings.TrimSpace(acceptanceAttr(node, "alt"))
	if n.embed {
		contentID := uid.New() + "@calnode"
		n.attachments = append(n.attachments, Attachment{
			Filename:    fmt.Sprintf("photo-%d.%s", n.imageCount, fileExt),
			ContentType: contentType, ContentID: contentID, Content: data,
		})
		fmt.Fprintf(&n.markup, `<img src="cid:%s" alt="%s" width="%d" style="display:block;max-width:100%%;height:auto;margin:8px 0;border:0;">`,
			contentID, stdhtml.EscapeString(alt), min(430, cfg.Width))
	} else {
		encoded = base64.StdEncoding.EncodeToString(data)
		n.encodedSize += len(encoded)
		fmt.Fprintf(&n.markup, `<img src="data:%s;base64,%s" alt="%s">`, contentType, encoded, stdhtml.EscapeString(alt))
	}
	if alt != "" {
		n.breakLine()
		n.text.WriteString(alt)
		n.text.WriteByte('\n')
	}
	return nil
}
