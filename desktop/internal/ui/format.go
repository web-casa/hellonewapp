package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

var osNames = map[string]string{"windows": "Windows", "macos": "macOS", "linux": "Linux"}

var archNames = map[string]string{"x86_64": "X86-64", "aarch64": "ARM64", "loongarch64": "LoongArch", "riscv64": "RISC-V"}

var archOrder = []string{"x86_64", "aarch64", "loongarch64", "riscv64"}

// plainMarkdown strips syntactic Markdown markers for plain desktop text labels
// while preserving fenced code blocks and inline code spans verbatim.
func plainMarkdown(src string) string {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	lines := strings.Split(src, "\n")
	var out []string
	inFence := false
	fenceMarker := ""
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inFence {
			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				inFence = true
				fenceMarker = trimmed[:3]
				continue
			}
			// Strip leading heading hashes only outside fenced code blocks.
			if strings.HasPrefix(trimmed, "#") {
				i := 0
				for i < len(trimmed) && trimmed[i] == '#' {
					i++
				}
				if i <= 6 && i < len(trimmed) && trimmed[i] == ' ' {
					line = strings.TrimSpace(trimmed[i+1:])
				}
			}
			line = stripInlineOutsideCode(line)
			out = append(out, line)
		} else {
			if strings.HasPrefix(trimmed, fenceMarker) {
				inFence = false
				fenceMarker = ""
				continue
			}
			out = append(out, line)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func stripInlineOutsideCode(line string) string {
	var b strings.Builder
	i := 0
	for i < len(line) {
		if line[i] == '`' {
			end := strings.IndexByte(line[i+1:], '`')
			if end >= 0 {
				// Preserve inline code content verbatim without surrounding backticks.
				b.WriteString(line[i+1 : i+1+end])
				i += end + 2
				continue
			}
			b.WriteByte('`')
			i++
			continue
		}
		if strings.HasPrefix(line[i:], "**") {
			end := strings.Index(line[i+2:], "**")
			if end > 0 {
				b.WriteString(line[i+2 : i+2+end])
				i += end + 4
				continue
			}
		}
		b.WriteByte(line[i])
		i++
	}
	return b.String()
}

// archName is the common name of a CPU code; one we don't know shows its code.
func archName(code string) string {
	if n, ok := archNames[code]; ok {
		return n
	}
	return code
}

func bytesText(n int64) string {
	mb := float64(n) / (1 << 20)
	switch {
	case n <= 0:
		return ""
	case mb >= 1024:
		return fmt.Sprintf("%.1f GB", mb/1024)
	case mb >= 100:
		return fmt.Sprintf("%.0f MB", mb)
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", mb), ".0") + " MB"
}

func msText(v float32) string {
	switch {
	case v <= 0:
		return ""
	case v >= 1000:
		return fmt.Sprintf("%.1f s", v/1000)
	}
	return fmt.Sprintf("%.0f ms", v)
}

func dateText(t time.Time, locale string) string {
	if t.IsZero() {
		return ""
	}
	if locale == "zh" {
		return t.Format("2006年1月2日")
	}
	return t.Format("2 Jan 2006")
}

// cellOf is the best support an app has for a system and CPU: "native",
// "emulated", "unknown", or "" for no build.
func cellOf(ts []Target, os, arch string) string {
	best := ""
	for _, t := range ts {
		if t.OS != os || t.Arch != arch {
			continue
		}
		switch {
		case t.native():
			return "native"
		case t.Mode == "emulated":
			best = "emulated"
		case best == "":
			best = "unknown"
		}
	}
	return best
}

// targetText says the builds in words, for tooltips and assistive technology.
func targetText(ts []Target, c Catalog, emulated string) string {
	var parts []string
	for _, os := range c.OS {
		var archs []string
		for _, a := range c.Arch {
			switch cellOf(ts, os.Code, a.Code) {
			case "":
			case "emulated":
				archs = append(archs, a.Name+" ("+emulated+")")
			default:
				archs = append(archs, a.Name)
			}
		}
		if len(archs) > 0 {
			parts = append(parts, os.Name+": "+strings.Join(archs, ", "))
		}
	}
	return strings.Join(parts, "; ")
}

func systemsText(ts []Target, c Catalog, emulated string) string {
	var out []string
	for _, os := range c.OS {
		mine := slices.DeleteFunc(slices.Clone(ts), func(t Target) bool { return t.OS != os.Code })
		if len(mine) == 0 {
			continue
		}
		name := os.Name
		if !slices.ContainsFunc(mine, func(t Target) bool { return t.Mode != "emulated" }) {
			name += " (" + emulated + ")"
		}
		out = append(out, name)
	}
	return strings.Join(out, ", ")
}
