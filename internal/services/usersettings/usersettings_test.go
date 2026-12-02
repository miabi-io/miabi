// Copyright (c) 2026 Jonas Kaninda.
//
// This file is part of Miabi.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package usersettings

import (
	"errors"
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

type fakeUsers struct {
	defaultWS map[uint]*uint
	ws        *models.WorkspaceWithRole
}

func (f *fakeUsers) DefaultWorkspace(userID uint) (*models.WorkspaceWithRole, error) {
	if f.defaultWS[userID] == nil {
		return nil, nil
	}
	return f.ws, nil
}

func (f *fakeUsers) SetDefaultWorkspace(userID uint, workspaceID *uint) error {
	if f.defaultWS == nil {
		f.defaultWS = map[uint]*uint{}
	}
	f.defaultWS[userID] = workspaceID
	return nil
}

func (f *fakeUsers) FindByID(id uint) (*models.User, error) {
	return &models.User{ID: id, DefaultWorkspaceID: f.defaultWS[id]}, nil
}

// The service resolves rows in place, so a shared pointer would write the resolved value back.
type fakeSettings struct{ rows map[uint]*models.UserSetting }

func (f *fakeSettings) Get(userID uint) (*models.UserSetting, error) {
	if s, ok := f.rows[userID]; ok {
		c := *s
		return &c, nil
	}
	d := models.DefaultUserSetting()
	d.UserID = userID
	return &d, nil
}

func (f *fakeSettings) Save(s *models.UserSetting) error {
	if f.rows == nil {
		f.rows = map[uint]*models.UserSetting{}
	}
	c := *s
	f.rows[s.UserID] = &c
	return nil
}

type fakeMembers struct {
	member map[[2]uint]bool
	system uint
}

func (f fakeMembers) IsSystem(id uint) (bool, error) { return f.system != 0 && id == f.system, nil }

func (f fakeMembers) FindMember(workspaceID, userID uint) (*models.WorkspaceMember, error) {
	if f.member[[2]uint{workspaceID, userID}] {
		return &models.WorkspaceMember{WorkspaceID: workspaceID, UserID: userID}, nil
	}
	return nil, errors.New("record not found")
}

func TestSetDefaultWorkspaceRequiresMembership(t *testing.T) {
	users := &fakeUsers{}
	s := NewService(users, &fakeSettings{}, fakeMembers{member: map[[2]uint]bool{{7, 1}: true}})

	other := uint(9)
	if err := s.SetDefaultWorkspace(1, &other); !errors.Is(err, ErrNotMember) {
		t.Fatalf("defaulting to a non-member workspace = %v, want ErrNotMember", err)
	}
	if users.defaultWS[1] != nil {
		t.Fatal("a refused default must not be written")
	}
	mine := uint(7)
	if err := s.SetDefaultWorkspace(1, &mine); err != nil {
		t.Fatalf("defaulting to a workspace the user belongs to = %v, want nil", err)
	}
	if err := s.SetDefaultWorkspace(1, nil); err != nil {
		t.Fatalf("clearing the default = %v, want nil", err)
	}
	if users.defaultWS[1] != nil {
		t.Fatal("clearing must store nil so the next read falls back to the oldest membership")
	}
}

func TestAdoptFirstWorkspaceOnlyClaimsOnce(t *testing.T) {
	users := &fakeUsers{}
	s := NewService(users, &fakeSettings{}, fakeMembers{})

	s.AdoptFirstWorkspace(1, 42)
	if users.defaultWS[1] == nil || *users.defaultWS[1] != 42 {
		t.Fatalf("first workspace = %v, want it adopted as the default", users.defaultWS[1])
	}
	s.AdoptFirstWorkspace(1, 99)
	if *users.defaultWS[1] != 42 {
		t.Fatal("a later workspace must not overwrite an existing default")
	}
}

func TestSaveValidatesEnums(t *testing.T) {
	s := NewService(&fakeUsers{}, &fakeSettings{}, fakeMembers{})

	bad := "chartreuse"
	if _, err := s.Save(1, Update{Theme: &bad}); !errors.Is(err, ErrInvalidTheme) {
		t.Fatalf("theme %q = %v, want ErrInvalidTheme", bad, err)
	}
	lang := "fr-CA"
	if _, err := s.Save(1, Update{Locale: &lang}); !errors.Is(err, ErrInvalidLocale) {
		t.Fatalf("locale %q = %v, want ErrInvalidLocale", lang, err)
	}
	view := "../../etc/passwd"
	if _, err := s.Save(1, Update{LandingView: &view}); !errors.Is(err, ErrInvalidLandingView) {
		t.Fatalf("landing view %q = %v, want ErrInvalidLandingView", view, err)
	}
	for _, tz := range []string{"Local", "Mars/Olympus", "+02:00", "../../etc/passwd"} {
		if _, err := s.Save(1, Update{Timezone: &tz}); !errors.Is(err, ErrInvalidTimezone) {
			t.Fatalf("timezone %q = %v, want ErrInvalidTimezone", tz, err)
		}
	}
}

func TestSaveAcceptsIANATimezones(t *testing.T) {
	s := NewService(&fakeUsers{}, &fakeSettings{}, fakeMembers{})
	for _, tz := range []string{"UTC", "Africa/Kinshasa", "America/Argentina/Buenos_Aires", " Europe/Paris "} {
		out, err := s.Save(1, Update{Timezone: &tz})
		if err != nil {
			t.Fatalf("timezone %q: %v", tz, err)
		}
		if want := strings.TrimSpace(tz); out.Timezone != want {
			t.Errorf("saved timezone = %q, want %q", out.Timezone, want)
		}
	}
}

func TestSavePartialUpdate(t *testing.T) {
	s := NewService(&fakeUsers{}, &fakeSettings{}, fakeMembers{})

	tz := "Europe/Berlin"
	if _, err := s.Save(1, Update{Timezone: &tz}); err != nil {
		t.Fatalf("save timezone: %v", err)
	}
	dark := "dark"
	out, err := s.Save(1, Update{Theme: &dark})
	if err != nil {
		t.Fatalf("save theme: %v", err)
	}
	if out.Timezone != tz {
		t.Fatalf("timezone = %q after a theme-only update, want it preserved", out.Timezone)
	}
	if out.Theme != models.ThemeDark {
		t.Fatalf("theme = %q, want dark", out.Theme)
	}
	if out.LandingView != "dashboard" {
		t.Fatalf("landing view = %q, want the default preserved", out.LandingView)
	}
}

func TestValidThemeAndLandingView(t *testing.T) {
	for _, ok := range []models.Theme{models.ThemeSystem, models.ThemeLight, models.ThemeDark} {
		if !models.ValidTheme(ok) {
			t.Fatalf("%q must be a valid theme", ok)
		}
	}
	if models.ValidTheme("") || models.ValidTheme("solarized") {
		t.Fatal("unknown themes must be refused")
	}
	if !models.ValidLandingView("dashboard") || !models.ValidLandingView("apps") {
		t.Fatal("known console sections must be accepted")
	}
	if models.ValidLandingView("") || models.ValidLandingView("admin") {
		t.Fatal("unknown or non-workspace sections must be refused")
	}
}

func TestDefaultUserSettingIsUsable(t *testing.T) {
	d := models.DefaultUserSetting()
	if !models.ValidTheme(d.Theme) || !models.ValidLocalePreference(d.Locale) || !models.ValidLandingView(d.LandingView) {
		t.Fatalf("defaults are not self-consistent: %+v", d)
	}
	if d.Timezone == "" || d.Locale == "" {
		t.Fatalf("defaults leave display fields empty: %+v", d)
	}
}

// The stored value stays empty, so changing the brand later still moves the account.
func TestUnsetAccentFollowsTheBrand(t *testing.T) {
	s := NewService(&fakeUsers{}, &fakeSettings{}, fakeMembers{})
	s.SetBrandAccent(func() (models.Accent, bool) { return models.AccentBlue, false })

	got, err := s.Get(7)
	if err != nil {
		t.Fatal(err)
	}
	if got.Accent != models.AccentBlue {
		t.Errorf("accent = %q, want the brand's blue", got.Accent)
	}
	if got.AccentLocked {
		t.Error("a default brand accent must not lock the picker")
	}
}

// A chosen accent is not a default and must survive whatever the operator sets.
func TestChosenAccentBeatsTheBrand(t *testing.T) {
	s := NewService(&fakeUsers{}, &fakeSettings{}, fakeMembers{})
	s.SetBrandAccent(func() (models.Accent, bool) { return models.AccentBlue, false })

	saved, err := s.Save(7, Update{Accent: ptrString(string(models.AccentSlate))})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if saved.Accent != models.AccentSlate {
		t.Errorf("accent after save = %q, want slate", saved.Accent)
	}
	got, _ := s.Get(7)
	if got.Accent != models.AccentSlate {
		t.Errorf("accent on read = %q, want the chosen slate", got.Accent)
	}
}

func TestAccentFallsBackWhenTheBrandIsUnusable(t *testing.T) {
	for name, f := range map[string]BrandAccent{
		"no provider":    nil,
		"empty brand":    func() (models.Accent, bool) { return "", false },
		"unknown accent": func() (models.Accent, bool) { return "chartreuse", false },
	} {
		t.Run(name, func(t *testing.T) {
			s := NewService(&fakeUsers{}, &fakeSettings{}, fakeMembers{})
			s.SetBrandAccent(f)
			got, err := s.Get(7)
			if err != nil {
				t.Fatal(err)
			}
			if got.Accent != models.AccentDefault {
				t.Errorf("accent = %q, want the default", got.Accent)
			}
		})
	}
}

// The personal pick is kept, so lifting the policy gives it back.
func TestEnforcedAccentOverridesAndKeepsAChoice(t *testing.T) {
	enforced := false
	s := NewService(&fakeUsers{}, &fakeSettings{}, fakeMembers{})
	s.SetBrandAccent(func() (models.Accent, bool) { return models.AccentBlue, enforced })

	if _, err := s.Save(7, Update{Accent: ptrString(string(models.AccentSlate))}); err != nil {
		t.Fatalf("save before enforcing: %v", err)
	}

	enforced = true
	got, err := s.Get(7)
	if err != nil {
		t.Fatal(err)
	}
	if got.Accent != models.AccentBlue || !got.AccentLocked {
		t.Errorf("enforced read = %q locked=%v, want blue and locked", got.Accent, got.AccentLocked)
	}
	if _, err := s.Save(7, Update{Accent: ptrString(string(models.AccentLime))}); !errors.Is(err, ErrAccentLocked) {
		t.Errorf("saving an accent under enforcement = %v, want ErrAccentLocked", err)
	}

	enforced = false
	got, _ = s.Get(7)
	if got.Accent != models.AccentSlate || got.AccentLocked {
		t.Errorf("after lifting = %q locked=%v, want the kept slate, unlocked", got.Accent, got.AccentLocked)
	}
}

// Enforcement covers the accent alone; the rest of the preferences still save.
func TestEnforcedAccentLeavesOtherPreferencesEditable(t *testing.T) {
	s := NewService(&fakeUsers{}, &fakeSettings{}, fakeMembers{})
	s.SetBrandAccent(func() (models.Accent, bool) { return models.AccentOrange, true })

	dark := "dark"
	out, err := s.Save(7, Update{Theme: &dark})
	if err != nil {
		t.Fatalf("save theme under an enforced accent: %v", err)
	}
	if out.Theme != models.ThemeDark || out.Accent != models.AccentOrange || !out.AccentLocked {
		t.Errorf("got theme=%q accent=%q locked=%v, want dark, orange, locked", out.Theme, out.Accent, out.AccentLocked)
	}
}

// Enforcing without a usable brand accent locks everyone to Miabi's own.
func TestEnforcedAccentWithoutABrandUsesTheDefault(t *testing.T) {
	s := NewService(&fakeUsers{}, &fakeSettings{}, fakeMembers{})
	s.SetBrandAccent(func() (models.Accent, bool) { return "", true })

	got, err := s.Get(7)
	if err != nil {
		t.Fatal(err)
	}
	if got.Accent != models.AccentDefault || !got.AccentLocked {
		t.Errorf("accent = %q locked=%v, want the default, locked", got.Accent, got.AccentLocked)
	}
}

func TestResolveLocale(t *testing.T) {
	for in, want := range map[string]string{
		"en": "en", "fr": "fr", "FR": "fr", "fr-CA": "fr", "en_US": "en",
		"de": "de", "de-AT": "de", "es": "es", "es-MX": "es", "it": "it", "pt": "pt", "pt-BR": "pt", "nl": "en", "zh-TW": "zh-tw", "zh-Hans": "zh-cn", "ja": "ja", "ko-KR": "ko", "": "en", "-fr": "en",
	} {
		if got := models.ResolveLocale(in); got != want {
			t.Errorf("ResolveLocale(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNewAccountsFollowTheBrowserLanguage(t *testing.T) {
	s := NewService(&fakeUsers{}, &fakeSettings{}, fakeMembers{})
	got, err := s.Get(1)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Locale != models.LocaleAuto {
		t.Errorf("new account locale = %q, want auto", got.Locale)
	}
	theme := "dark"
	saved, err := s.Save(2, Update{Theme: &theme})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if saved.Locale != models.LocaleAuto {
		t.Errorf("saving another preference wrote locale %q, want auto", saved.Locale)
	}
}

func TestAutoLocaleIsKept(t *testing.T) {
	s := NewService(&fakeUsers{}, &fakeSettings{}, fakeMembers{})
	auto := models.LocaleAuto
	got, err := s.Save(1, Update{Locale: &auto})
	if err != nil {
		t.Fatalf("save auto: %v", err)
	}
	if got.Locale != models.LocaleAuto {
		t.Errorf("locale = %q, want auto: resolving it would pin English", got.Locale)
	}
}

func TestGetResolvesALegacyLocale(t *testing.T) {
	legacy := models.DefaultUserSetting()
	legacy.UserID, legacy.Locale = 7, "fr-CA"
	s := NewService(&fakeUsers{}, &fakeSettings{rows: map[uint]*models.UserSetting{7: &legacy}}, fakeMembers{})

	got, err := s.Get(7)
	if err != nil {
		t.Fatal(err)
	}
	if got.Locale != models.LocaleFrench {
		t.Errorf("locale = %q, want fr", got.Locale)
	}
}

func ptrString(s string) *string { return &s }

func TestSystemWorkspaceIsNeverTheDefault(t *testing.T) {
	users := &fakeUsers{}
	s := NewService(users, &fakeSettings{}, fakeMembers{member: map[[2]uint]bool{{3, 1}: true}, system: 3})
	system := uint(3)
	if err := s.SetDefaultWorkspace(1, &system); !errors.Is(err, ErrSystemDefault) {
		t.Fatalf("defaulting to the system workspace = %v, want ErrSystemDefault", err)
	}
	s.AdoptFirstWorkspace(1, system)
	if users.defaultWS[1] != nil {
		t.Fatal("the system workspace was adopted as the default")
	}
}
