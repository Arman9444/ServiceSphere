// Package rag implements the knowledge assistant: Markdown documents are
// split into heading-aware chunks, indexed for full-text and vector search,
// retrieved with the caller's visibility applied, and answered with numbered
// citations. When nothing relevant is found it says so instead of guessing.
package rag

import (
	"strings"

	"github.com/Arman9444/ServiceSphere/internal/ai/llm"
)

// Chunk is one retrievable passage of a document.
type Chunk struct {
	Heading string // "Section › Subsection"
	Content string
	Tokens  int
}

// Chunking parameters. ~350 tokens keeps a chunk to one topic while giving the
// model enough context; the overlap repeats the last paragraph of a split
// section at the start of the next chunk so sentences are not orphaned.
const (
	MaxChunkTokens = 350
	OverlapTokens  = 60
)

// ParseFrontMatter splits an optional "---\nkey: value\n---" header from body.
func ParseFrontMatter(raw string) (map[string]string, string) {
	meta := map[string]string{}
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return meta, s
	}
	end := strings.Index(s[4:], "\n---")
	if end < 0 {
		return meta, s
	}
	header := s[4 : 4+end]
	body := strings.TrimLeft(s[4+end+4:], "\n")
	for _, line := range strings.Split(header, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if i := strings.Index(v, "#"); i >= 0 { // trailing comment
			v = v[:i]
		}
		meta[strings.TrimSpace(strings.ToLower(k))] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	return meta, body
}

type section struct {
	path []string
	body []string // paragraphs
}

// ChunkMarkdown splits a Markdown document into chunks that never cross a
// heading boundary. Long sections are split on paragraph boundaries (and very
// long paragraphs on sentence boundaries) with a small overlap.
func ChunkMarkdown(title, markdown string, maxTokens, overlap int) []Chunk {
	if maxTokens <= 0 {
		maxTokens = MaxChunkTokens
	}
	text := strings.ReplaceAll(markdown, "\r\n", "\n")
	var sections []section
	cur := section{path: nil}
	var para []string
	flushPara := func() {
		if p := strings.TrimSpace(strings.Join(para, "\n")); p != "" {
			cur.body = append(cur.body, p)
		}
		para = para[:0]
	}
	flushSection := func() {
		flushPara()
		if len(cur.body) > 0 {
			sections = append(sections, cur)
		}
	}
	inCode := false
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inCode = !inCode
		}
		if !inCode && strings.HasPrefix(trimmed, "#") {
			level := len(trimmed) - len(strings.TrimLeft(trimmed, "#"))
			heading := strings.TrimSpace(trimmed[level:])
			if level >= 1 && level <= 6 && heading != "" {
				flushSection()
				path := append([]string(nil), cur.path...)
				// Level 1 is the document title; nest levels 2.. under it.
				depth := level - 1
				if depth < 0 {
					depth = 0
				}
				if depth > len(path) {
					depth = len(path)
				}
				path = append(path[:depth], heading)
				cur = section{path: path}
				continue
			}
		}
		if trimmed == "" && !inCode {
			flushPara()
			continue
		}
		para = append(para, line)
	}
	flushSection()

	var out []Chunk
	for _, s := range sections {
		heading := headingFor(title, s.path)
		for _, body := range packParagraphs(s.body, maxTokens, overlap) {
			out = append(out, Chunk{Heading: heading, Content: body, Tokens: llm.EstimateTokens(heading + "\n" + body)})
		}
	}
	return out
}

func headingFor(title string, path []string) string {
	parts := make([]string, 0, len(path))
	for i, p := range path {
		if i == 0 && strings.EqualFold(p, title) {
			continue // the H1 repeats the title
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return title
	}
	return strings.Join(parts, " › ")
}

// packParagraphs greedily packs paragraphs into chunks of at most maxTokens.
func packParagraphs(paras []string, maxTokens, overlap int) []string {
	// Split any oversized paragraph into sentence groups first.
	var units []string
	for _, p := range paras {
		if llm.EstimateTokens(p) <= maxTokens {
			units = append(units, p)
			continue
		}
		units = append(units, splitSentences(p, maxTokens)...)
	}
	var chunks []string
	var cur []string
	size := 0
	for _, u := range units {
		t := llm.EstimateTokens(u)
		if size > 0 && size+t > maxTokens {
			chunks = append(chunks, strings.Join(cur, "\n\n"))
			// Carry the last unit over when it is small enough to be useful context.
			last := cur[len(cur)-1]
			if overlap > 0 && llm.EstimateTokens(last) <= overlap {
				cur, size = []string{last}, llm.EstimateTokens(last)
			} else {
				cur, size = nil, 0
			}
		}
		cur = append(cur, u)
		size += t
	}
	if len(cur) > 0 {
		chunks = append(chunks, strings.Join(cur, "\n\n"))
	}
	return chunks
}

func splitSentences(p string, maxTokens int) []string {
	var out []string
	var b strings.Builder
	for _, r := range p {
		b.WriteRune(r)
		if (r == '.' || r == '!' || r == '?' || r == '।') && llm.EstimateTokens(b.String()) >= maxTokens/2 {
			out = append(out, strings.TrimSpace(b.String()))
			b.Reset()
		}
	}
	if s := strings.TrimSpace(b.String()); s != "" {
		out = append(out, s)
	}
	return out
}
