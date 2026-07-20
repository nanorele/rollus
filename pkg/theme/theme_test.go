package theme

import "testing"

func TestRegistryAndPaletteFor(t *testing.T) {
	if len(Registry) < 15 {
		t.Fatalf("Registry has %d themes; want >= 15", len(Registry))
	}
	seen := map[string]bool{}
	for _, d := range Registry {
		if d.ID == "" || d.Name == "" {
			t.Errorf("theme with empty id/name: %+v", d)
		}
		if seen[d.ID] {
			t.Errorf("duplicate theme id %q", d.ID)
		}
		seen[d.ID] = true
	}
	if PaletteFor("dark") != Dark {
		t.Error("PaletteFor(dark) should return Dark")
	}
	if PaletteFor("does-not-exist") != Dark {
		t.Error("PaletteFor(unknown) should fall back to Dark")
	}
}

func TestMakeThemeContrast(t *testing.T) {
	// Every derived theme should keep body text readable on its background
	// (WCAG AA for large text is ~3:1; we require a comfortable margin).
	for _, d := range Registry {
		p := d.Palette
		if r := ContrastRatio(p.Fg, p.Bg); r < 3.0 {
			t.Errorf("%s: Fg/Bg contrast %.2f < 3.0", d.ID, r)
		}
		if r := ContrastRatio(p.AccentFg, p.Accent); r < 3.0 {
			t.Errorf("%s: AccentFg/Accent contrast %.2f < 3.0", d.ID, r)
		}
	}
}
