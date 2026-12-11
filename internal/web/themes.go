package web

import (
	"context"
	"encoding/json"
	"html/template"
	"regexp"
	"strings"
)

// Theme is a resolved color scheme applied as CSS variables.
type Theme struct {
	Name   string
	Label  string
	IsDark bool
	Vars   map[string]string
	Inline template.CSS
}

// ThemeColors is the editable color set for the custom theme.
type ThemeColors struct {
	BG       string `json:"bg"`
	Surface  string `json:"surface"`
	Surface2 string `json:"surface2"`
	Border   string `json:"border"`
	Text     string `json:"text"`
	Muted    string `json:"muted"`
	Accent   string `json:"accent"`
	Accent2  string `json:"accent2"`
	Sidebar  string `json:"sidebar"`
}

// ThemeOption is shown in the settings picker.
type ThemeOption struct {
	Name   string
	Label  string
	Swatch []string
	IsDark bool
}

var themeOrder = []string{"midnight", "crimson", "obsidian", "ember", "ash", "paper", "noir"}

var themeLabels = map[string]string{
	"midnight": "Midnight",
	"crimson":  "Crimson",
	"obsidian": "Obsidian",
	"ember":    "Ember",
	"ash":      "Ash",
	"paper":    "Paper",
	"noir":     "Noir",
	"custom":   "Custom",
}

func defaultVars() map[string]string {
	return map[string]string{
		"bg":       "#0D0B1A",
		"surface":  "#151228",
		"surface2": "#1D1938",
		"border":   "#2C2548",
		"text":     "#FFFFFF",
		"muted":    "#A7A1C4",
		"accent":   "#E5374B",
		"accent2":  "#FF7A8A",
		"sidebar":  "#090713",
	}
}

var presetVars = map[string]map[string]string{
	"midnight": defaultVars(),
	"crimson": {
		"bg": "#0B0508", "surface": "#160A10", "surface2": "#221018",
		"border": "#3A1823", "text": "#FFFFFF", "muted": "#C2A1AA",
		"accent": "#FF1F44", "accent2": "#FF6B85", "sidebar": "#070306",
	},
	"obsidian": {
		"bg": "#000000", "surface": "#0C0C0C", "surface2": "#161616",
		"border": "#2A2A2A", "text": "#FFFFFF", "muted": "#A0A0A0",
		"accent": "#E00A28", "accent2": "#FF4D67", "sidebar": "#000000",
	},
	"ember": {
		"bg": "#120B08", "surface": "#1B100B", "surface2": "#26170F",
		"border": "#3B2418", "text": "#FFF6F1", "muted": "#BFA79A",
		"accent": "#E0432A", "accent2": "#FF8A65", "sidebar": "#0C0705",
	},
	"ash": {
		"bg": "#101012", "surface": "#18181B", "surface2": "#212126",
		"border": "#303036", "text": "#FAFAFA", "muted": "#A1A1AA",
		"accent": "#DC2626", "accent2": "#F87171", "sidebar": "#0B0B0D",
	},
	"paper": {
		"bg": "#FAF7F7", "surface": "#FFFFFF", "surface2": "#F2ECEC",
		"border": "#E2D6D6", "text": "#141013", "muted": "#6B5F66",
		"accent": "#C81E3A", "accent2": "#9F1239", "sidebar": "#F1E9EA",
	},
	"noir": {
		"bg": "#050505", "surface": "#101010", "surface2": "#1A1A1A",
		"border": "#262626", "text": "#F5F5F5", "muted": "#9C9C9C",
		"accent": "#FF0033", "accent2": "#FFFFFF", "sidebar": "#000000",
	},
}

var darkThemes = map[string]bool{
	"midnight": true, "crimson": true, "obsidian": true,
	"ember": true, "ash": true, "noir": true, "custom": true,
}

var hexRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// ResolveTheme loads the selected theme from settings.
func (s *Server) ResolveTheme(ctx context.Context) Theme {
	name, err := s.store.GetSetting(ctx, "theme", "midnight")
	if err != nil || name == "" {
		name = "midnight"
	}
	base := defaultVars()
	if name == "custom" {
		if raw, err := s.store.GetSetting(ctx, "theme_custom", ""); err == nil && raw != "" {
			var c ThemeColors
			if json.Unmarshal([]byte(raw), &c) == nil {
				for k, v := range map[string]string{
					"bg": c.BG, "surface": c.Surface, "surface2": c.Surface2,
					"border": c.Border, "text": c.Text, "muted": c.Muted,
					"accent": c.Accent, "accent2": c.Accent2, "sidebar": c.Sidebar,
				} {
					if hexRE.MatchString(v) {
						base[k] = v
					}
				}
			}
		}
	} else if vars, ok := presetVars[name]; ok {
		for k, v := range vars {
			base[k] = v
		}
	} else {
		name = "midnight"
	}
	return Theme{Name: name, Label: themeLabels[name], IsDark: darkThemes[name], Vars: base, Inline: cssVars(base, darkThemes[name])}
}

func cssVars(v map[string]string, dark bool) template.CSS {
	var b strings.Builder
	b.WriteString(":root{")
	if dark {
		b.WriteString("color-scheme:dark;")
	} else {
		b.WriteString("color-scheme:light;")
	}
	order := []string{"bg", "surface", "surface2", "border", "text", "muted", "accent", "accent2", "sidebar"}
	for _, k := range order {
		b.WriteString("--")
		b.WriteString(k)
		b.WriteString(":")
		b.WriteString(v[k])
		b.WriteString(";")
	}
	b.WriteString("--on-accent:#FFFFFF;}")
	return template.CSS(b.String())
}

// ThemeOptions returns the preset list for settings.
func ThemeOptions() []ThemeOption {
	var out []ThemeOption
	for _, name := range themeOrder {
		v := presetVars[name]
		out = append(out, ThemeOption{
			Name: name, Label: themeLabels[name],
			Swatch: []string{v["bg"], v["text"], v["accent"]},
			IsDark: darkThemes[name],
		})
	}
	return out
}

// CurrentCustom returns the custom color set (defaults for missing values).
func (s *Server) CurrentCustom(ctx context.Context) ThemeColors {
	vars := defaultVars()
	if raw, err := s.store.GetSetting(ctx, "theme_custom", ""); err == nil && raw != "" {
		var c ThemeColors
		if json.Unmarshal([]byte(raw), &c) == nil {
			for k, v := range map[string]*string{
				"bg": &c.BG, "surface": &c.Surface, "surface2": &c.Surface2,
				"border": &c.Border, "text": &c.Text, "muted": &c.Muted,
				"accent": &c.Accent, "accent2": &c.Accent2, "sidebar": &c.Sidebar,
			} {
				if !hexRE.MatchString(*v) {
					*v = vars[k]
				}
			}
			return c
		}
	}
	return ThemeColors{
		BG: vars["bg"], Surface: vars["surface"], Surface2: vars["surface2"],
		Border: vars["border"], Text: vars["text"], Muted: vars["muted"],
		Accent: vars["accent"], Accent2: vars["accent2"], Sidebar: vars["sidebar"],
	}
}
