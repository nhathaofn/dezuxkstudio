package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	domainagent "app/internal/domain/agent"
	"app/internal/engine"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestFrontmatterParseRenderAndSlugValidation(t *testing.T) {
	valid := []string{"a", "brief-structuring", "reviewer-2", strings.Repeat("a", 64)}
	for _, s := range valid {
		if err := validateCustomizationSlug(s); err != nil {
			t.Errorf("expected slug %q valid, got %v", s, err)
		}
	}
	invalid := []string{"", " ", "../evil", "Upper", "a_b", "a b", "-start", "end-", strings.Repeat("a", 65)}
	for _, s := range invalid {
		if err := validateCustomizationSlug(s); err == nil {
			t.Errorf("expected slug %q rejected", s)
		}
	}

	skillMD := renderSkillMarkdown("my-skill", "Desc: #1", true, false, "# Heading\n\nBody line")
	parsedSkill, err := parseMarkdownFrontmatter([]byte(skillMD))
	if err != nil {
		t.Fatalf("parse skill markdown: %v", err)
	}
	if got := fmString(parsedSkill.Fields, "name"); got != "my-skill" {
		t.Fatalf("skill name = %q, want my-skill", got)
	}
	if got := fmString(parsedSkill.Fields, "description"); got != "Desc: #1" {
		t.Fatalf("skill description = %q, want %q", got, "Desc: #1")
	}
	if !fmBool(parsedSkill.Fields, "user-invocable", false) {
		t.Fatal("expected user-invocable = true")
	}
	if fmBool(parsedSkill.Fields, "enabled", true) {
		t.Fatal("expected enabled = false")
	}
	if parsedSkill.Body != "# Heading\n\nBody line" {
		t.Fatalf("unexpected skill body: %q", parsedSkill.Body)
	}

	subMD := renderSubagentMarkdown(
		"code-checker",
		"Checks files cleanly",
		[]string{"review-checklist", "brief-structuring"},
		[]string{"workspace_read_file", "workspace_search_text"},
		"claude",
		"claude-sonnet-4-5",
		true,
		"Inspect carefully.",
	)
	parsedSub, err := parseMarkdownFrontmatter([]byte(subMD))
	if err != nil {
		t.Fatalf("parse subagent markdown: %v", err)
	}
	if got := fmStringSlice(parsedSub.Fields, "skills"); len(got) != 2 || got[0] != "review-checklist" {
		t.Fatalf("skills slice mismatch: %v", got)
	}
	if got := fmStringSlice(parsedSub.Fields, "tools"); len(got) != 2 || got[1] != "workspace_search_text" {
		t.Fatalf("tools slice mismatch: %v", got)
	}
	if fmString(parsedSub.Fields, "provider") != "claude" || fmString(parsedSub.Fields, "model") != "claude-sonnet-4-5" {
		t.Fatalf("provider/model mismatch: %+v", parsedSub.Fields)
	}
}

func TestCustomizationManagerSHA256SyncMatrix(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "agent-customizations")
	mgr := newCustomizationManager(dir)
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatalf("EnsureSynced: %v", err)
	}

	snap, err := mgr.Snapshot([]string{"workspace_read_file"})
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Skills) < 2 || len(snap.Subagents) < 2 {
		t.Fatalf("expected built-in starter skills & subagents, got %d skills / %d subagents", len(snap.Skills), len(snap.Subagents))
	}

	// Verify built-in skill starts as managed.
	var foundBrief *domainagent.SkillInfo
	for i := range snap.Skills {
		if snap.Skills[i].Name == "brief-structuring" {
			foundBrief = &snap.Skills[i]
			break
		}
	}
	if foundBrief == nil || foundBrief.SourceState != domainagent.CustomizationManaged || !foundBrief.BuiltIn {
		t.Fatalf("expected managed built-in brief-structuring, got %+v", foundBrief)
	}

	// Simulate user editing the built-in file directly on disk -> user_modified, preserved across EnsureSynced.
	_, skillDiskPath := mgr.targetFor(domainagent.CustomizationSkill, "brief-structuring")
	customBody := renderSkillMarkdown("brief-structuring", "User edited", true, true, "User custom instructions")
	if err := os.WriteFile(skillDiskPath, []byte(customBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatal(err)
	}
	readBack, err := os.ReadFile(skillDiskPath)
	if err != nil || !strings.Contains(string(readBack), "User custom instructions") {
		t.Fatalf("EnsureSynced overwrote user_modified built-in: err=%v body=%q", err, string(readBack))
	}
	snap, _ = mgr.Snapshot(nil)
	for _, sk := range snap.Skills {
		if sk.Name == "brief-structuring" && sk.SourceState != domainagent.CustomizationUserModified {
			t.Fatalf("expected user_modified state after external edit, got %s", sk.SourceState)
		}
	}

	// Delete built-in -> tombstone persists across EnsureSynced until RestoreBuiltIn.
	if err := mgr.Delete(domainagent.CustomizationSkill, "brief-structuring"); err != nil {
		t.Fatalf("Delete built-in: %v", err)
	}
	if _, err := os.Stat(skillDiskPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected deleted built-in removed from disk, stat err=%v", err)
	}
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(skillDiskPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("tombstoned built-in resurrected by EnsureSynced!")
	}
	snap, _ = mgr.Snapshot(nil)
	var tombstoned bool
	for _, sk := range snap.Skills {
		if sk.Name == "brief-structuring" {
			tombstoned = sk.Tombstoned && sk.SourceState == domainagent.CustomizationTombstone
		}
	}
	if !tombstoned {
		t.Fatal("expected brief-structuring to report tombstoned=true, state=tombstone")
	}

	// RestoreBuiltIn brings back the built-in with managed state.
	if err := mgr.RestoreBuiltIn(domainagent.CustomizationSkill, "brief-structuring"); err != nil {
		t.Fatalf("RestoreBuiltIn: %v", err)
	}
	snap, _ = mgr.Snapshot(nil)
	var restoredManaged bool
	for _, sk := range snap.Skills {
		if sk.Name == "brief-structuring" {
			restoredManaged = !sk.Tombstoned && sk.SourceState == domainagent.CustomizationManaged
		}
	}
	if !restoredManaged {
		t.Fatal("expected restored built-in to return to managed state")
	}

	// Custom (user_only) skill save & clean delete.
	if err := mgr.SaveSkill("my-custom-skill", "Custom desc", true, true, "Custom steps"); err != nil {
		t.Fatalf("SaveSkill: %v", err)
	}
	snap, _ = mgr.Snapshot(nil)
	var foundCustom bool
	for _, sk := range snap.Skills {
		if sk.Name == "my-custom-skill" && sk.SourceState == domainagent.CustomizationUserOnly && !sk.BuiltIn {
			foundCustom = true
		}
	}
	if !foundCustom {
		t.Fatal("expected user_only custom skill in snapshot")
	}
	if err := mgr.Delete(domainagent.CustomizationSkill, "my-custom-skill"); err != nil {
		t.Fatalf("Delete custom skill: %v", err)
	}
	snap, _ = mgr.Snapshot(nil)
	for _, sk := range snap.Skills {
		if sk.Name == "my-custom-skill" {
			t.Fatalf("custom skill should disappear cleanly after Delete, got %+v", sk)
		}
	}
}

func readTestCustomizationManifest(t *testing.T, mgr *customizationManager) customizationManifest {
	t.Helper()
	raw, err := os.ReadFile(mgr.manifestPath())
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var mf customizationManifest
	if err := json.Unmarshal(raw, &mf); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	return mf
}

func TestCompanionResourcesSyncAndReadSkill(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "agent-customizations")
	mgr := newCustomizationManager(dir)
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatalf("EnsureSynced: %v", err)
	}

	expected := []struct {
		skill   string
		res     string
		snippet string
	}{
		{"film-director", "references/long-episode-playbook.md", "Long-Episode Production Playbook"},
		{"screenplay-normalize", "references/format-adaptation.md", "Format Adaptation"},
		{"prompt-authoring", "references/cinematic-rules.md", "Cinematic Prompting"},
	}

	mf := readTestCustomizationManifest(t, mgr)
	for _, tc := range expected {
		rel := "skills/" + tc.skill + "/" + tc.res
		rec, ok := mf.Resources[rel]
		if !ok || rec.State != domainagent.CustomizationManaged {
			t.Fatalf("expected managed manifest resource %q, got ok=%v rec=%+v", rel, ok, rec)
		}
		if _, err := os.Stat(mgr.diskPath(rel)); err != nil {
			t.Fatalf("expected companion file %q on disk: %v", rel, err)
		}

		sk, skillBody, err := mgr.ReadSkill(tc.skill, "")
		if err != nil {
			t.Fatalf("ReadSkill(%q, \"\"): %v", tc.skill, err)
		}
		if skillBody == "" {
			t.Fatalf("expected non-empty SKILL.md body for %q", tc.skill)
		}
		var listed bool
		for _, r := range sk.Resources {
			if r == tc.res {
				listed = true
				break
			}
		}
		if !listed {
			t.Fatalf("expected ReadSkill(%q, \"\") resources to include %q, got %v", tc.skill, tc.res, sk.Resources)
		}

		_, resBody, err := mgr.ReadSkill(tc.skill, tc.res)
		if err != nil {
			t.Fatalf("ReadSkill(%q, %q): %v", tc.skill, tc.res, err)
		}
		if !strings.Contains(resBody, tc.snippet) {
			t.Fatalf("expected %q body to contain %q, got:\n%s", rel, tc.snippet, resBody)
		}
	}

	if _, _, err := mgr.ReadSkill("film-director", "../screenplay-normalize/SKILL.md"); err == nil {
		t.Fatal("expected path traversal resource request to fail")
	}

	// Tier-1 catalog must remain compact and omit companion reference files/bodies.
	skillsBlock, _ := mgr.PromptCatalogBlocks()
	if !strings.Contains(skillsBlock, "film-director") {
		t.Fatalf("expected film-director in Tier-1 catalog, got:\n%s", skillsBlock)
	}
	for _, leak := range []string{"long-episode-playbook.md", "format-adaptation.md", "cinematic-rules.md", "Long-Episode Production Playbook"} {
		if strings.Contains(skillsBlock, leak) {
			t.Fatalf("Tier-1 catalog should remain compact; unexpected %q in:\n%s", leak, skillsBlock)
		}
	}
}

func TestCompanionResourcesFastForwardAndUserModified(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "agent-customizations")
	mgr := newCustomizationManager(dir)
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatalf("initial EnsureSynced: %v", err)
	}

	ffRel := "skills/film-director/references/long-episode-playbook.md"
	umRel := "skills/screenplay-normalize/references/format-adaptation.md"

	// Simulate user editing format-adaptation.md directly on disk.
	userEdit := []byte("# Custom Adaptation Rules\nKeep user edits intact.\n")
	if err := os.WriteFile(mgr.diskPath(umRel), userEdit, 0o600); err != nil {
		t.Fatal(err)
	}

	// Simulate newer embedded built-in versions for both companion files.
	v2Playbook := normalizeCustomizationBytes([]byte("# Long-Episode Playbook v2\nUpdated built-in guidance.\n"))
	v2Adaptation := normalizeCustomizationBytes([]byte("# Format Adaptation v2\nShould not overwrite user edit.\n"))
	mgr.builtinResources[ffRel] = builtinResource{
		ParentSkill: "film-director",
		RelPath:     ffRel,
		Content:     v2Playbook,
		Hash:        sha256HexBytes(v2Playbook),
	}
	mgr.builtinResources[umRel] = builtinResource{
		ParentSkill: "screenplay-normalize",
		RelPath:     umRel,
		Content:     v2Adaptation,
		Hash:        sha256HexBytes(v2Adaptation),
	}

	if err := mgr.EnsureSynced(); err != nil {
		t.Fatalf("upgrade EnsureSynced: %v", err)
	}

	// Managed untouched resource fast-forwards to v2.
	gotFF, err := os.ReadFile(mgr.diskPath(ffRel))
	if err != nil {
		t.Fatal(err)
	}
	if string(gotFF) != string(v2Playbook) {
		t.Fatalf("expected fast-forward upgrade to v2, got:\n%s", string(gotFF))
	}

	// User-modified resource stays intact on disk and keeps user_modified state.
	gotUM, err := os.ReadFile(mgr.diskPath(umRel))
	if err != nil {
		t.Fatal(err)
	}
	if string(gotUM) != string(userEdit) {
		t.Fatalf("expected user-modified companion file preserved, got:\n%s", string(gotUM))
	}

	// Re-running EnsureSynced preserves both states cleanly.
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatal(err)
	}
	mf := readTestCustomizationManifest(t, mgr)
	if rec := mf.Resources[ffRel]; rec.State != domainagent.CustomizationManaged || rec.BaseHash != sha256HexBytes(v2Playbook) || rec.LocalHash != sha256HexBytes(v2Playbook) {
		t.Fatalf("unexpected manifest record for fast-forwarded resource: %+v", rec)
	}
	if rec := mf.Resources[umRel]; rec.State != domainagent.CustomizationUserModified || rec.BaseHash != sha256HexBytes(v2Adaptation) || rec.LocalHash != sha256HexBytes(userEdit) {
		t.Fatalf("unexpected manifest record for user_modified resource: %+v", rec)
	}
}

func TestCompanionResourcesTombstonesAndRestore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "agent-customizations")
	mgr := newCustomizationManager(dir)
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatalf("EnsureSynced: %v", err)
	}

	// 1. Delete only a companion resource on disk -> tombstone persists across EnsureSynced & upgrades.
	cinematicRel := "skills/prompt-authoring/references/cinematic-rules.md"
	if err := os.Remove(mgr.diskPath(cinematicRel)); err != nil {
		t.Fatal(err)
	}
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mgr.diskPath(cinematicRel)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected deleted companion resource to remain absent, stat err=%v", err)
	}
	v2Cinematic := normalizeCustomizationBytes([]byte("# Cinematic Rules v2\n"))
	mgr.builtinResources[cinematicRel] = builtinResource{
		ParentSkill: "prompt-authoring",
		RelPath:     cinematicRel,
		Content:     v2Cinematic,
		Hash:        sha256HexBytes(v2Cinematic),
	}
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mgr.diskPath(cinematicRel)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("tombstoned companion resource resurrected after upgrade!")
	}
	mf := readTestCustomizationManifest(t, mgr)
	if rec := mf.Resources[cinematicRel]; rec.State != domainagent.CustomizationTombstone || rec.BaseHash != sha256HexBytes(v2Cinematic) {
		t.Fatalf("expected tombstoned resource with refreshed BaseHash, got %+v", rec)
	}
	if _, _, err := mgr.ReadSkill("prompt-authoring", "references/cinematic-rules.md"); err == nil {
		t.Fatal("expected ReadSkill on tombstoned companion resource to fail")
	}
	if err := mgr.RestoreBuiltIn(domainagent.CustomizationSkill, "prompt-authoring"); err != nil {
		t.Fatalf("RestoreBuiltIn(prompt-authoring): %v", err)
	}
	if _, content, err := mgr.ReadSkill("prompt-authoring", "references/cinematic-rules.md"); err != nil || content != string(v2Cinematic) {
		t.Fatalf("expected restored companion resource content, err=%v content=%q", err, content)
	}

	// 2. Delete parent skill -> tombstones built-in resources, removes non-built-in resource entries,
	//    and prevents both existing and newly-added built-in references from resurrecting.
	playbookRel := "skills/film-director/references/long-episode-playbook.md"
	staleRel := "skills/film-director/references/stale-custom.md"
	mf = readTestCustomizationManifest(t, mgr)
	mf.Resources[staleRel] = manifestRecord{
		Kind:      domainagent.CustomizationSkill,
		Name:      "film-director",
		RelPath:   staleRel,
		LocalHash: "deadbeef",
		State:     domainagent.CustomizationUserOnly,
	}
	if err := mgr.saveManifestLocked(mf); err != nil {
		t.Fatal(err)
	}

	if err := mgr.Delete(domainagent.CustomizationSkill, "film-director"); err != nil {
		t.Fatalf("Delete(film-director): %v", err)
	}
	if _, err := os.Stat(mgr.diskPath(playbookRel)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected deleted skill companion resource absent, stat err=%v", err)
	}
	mf = readTestCustomizationManifest(t, mgr)
	if _, exists := mf.Resources[staleRel]; exists {
		t.Fatalf("expected non-built-in resource entry %q deleted with parent skill", staleRel)
	}
	if rec := mf.Resources[playbookRel]; rec.State != domainagent.CustomizationTombstone {
		t.Fatalf("expected built-in resource %q tombstoned, got %+v", playbookRel, rec)
	}

	// Even when a brand-new built-in resource is added to a tombstoned parent skill, EnsureSynced keeps it absent.
	extraRel := "skills/film-director/references/extra-guide.md"
	extraBody := normalizeCustomizationBytes([]byte("# Extra Guide\n"))
	mgr.builtinResources[extraRel] = builtinResource{
		ParentSkill: "film-director",
		RelPath:     extraRel,
		Content:     extraBody,
		Hash:        sha256HexBytes(extraBody),
	}
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mgr.diskPath(playbookRel)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("playbook resurrected despite tombstoned parent skill!")
	}
	if _, err := os.Stat(mgr.diskPath(extraRel)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("new companion resource materialized under tombstoned parent skill!")
	}

	// RestoreBuiltIn(film-director) restores SKILL.md and all built-in companion resources to managed state.
	if err := mgr.RestoreBuiltIn(domainagent.CustomizationSkill, "film-director"); err != nil {
		t.Fatalf("RestoreBuiltIn(film-director): %v", err)
	}
	if _, err := os.Stat(mgr.diskPath("skills/film-director/SKILL.md")); err != nil {
		t.Fatalf("expected restored SKILL.md on disk: %v", err)
	}
	if _, err := os.Stat(mgr.diskPath(playbookRel)); err != nil {
		t.Fatalf("expected restored playbook on disk: %v", err)
	}
	mf = readTestCustomizationManifest(t, mgr)
	if rec := mf.Entries["skills/film-director/SKILL.md"]; rec.State != domainagent.CustomizationManaged {
		t.Fatalf("expected restored SKILL.md managed, got %+v", rec)
	}
	if rec := mf.Resources[playbookRel]; rec.State != domainagent.CustomizationManaged {
		t.Fatalf("expected restored playbook managed, got %+v", rec)
	}
	sk, body, err := mgr.ReadSkill("film-director", "references/long-episode-playbook.md")
	if err != nil || !strings.Contains(body, "Long-Episode Production Playbook") {
		t.Fatalf("expected ReadSkill after restore to return playbook, err=%v body=%q", err, body)
	}
	if len(sk.Resources) < 1 {
		t.Fatalf("expected restored skill Resources populated, got %v", sk.Resources)
	}
}

func TestCompanionResourcesBackwardCompatibleManifest(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "agent-customizations")
	if err := os.MkdirAll(filepath.Join(dir, "skills", "screenplay-normalize"), 0o700); err != nil {
		t.Fatal(err)
	}

	// Simulate an older .manifest.json without a "resources" field where film-director was tombstoned.
	legacyManifest := `{
  "version": 1,
  "entries": {
    "skills/film-director/SKILL.md": {
      "kind": "skill",
      "name": "film-director",
      "rel_path": "skills/film-director/SKILL.md",
      "base_hash": "legacy-hash",
      "state": "tombstone"
    }
  }
}
`
	if err := os.WriteFile(filepath.Join(dir, customizationManifestFile), []byte(legacyManifest), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := newCustomizationManager(dir)
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatalf("EnsureSynced on legacy manifest: %v", err)
	}

	// Tombstoned parent skill from legacy manifest must not resurrect its newly introduced companion reference.
	playbookPath := mgr.diskPath("skills/film-director/references/long-episode-playbook.md")
	if _, err := os.Stat(playbookPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected legacy tombstoned skill reference absent, stat err=%v", err)
	}
	// Active skill's companion reference is materialized automatically.
	adaptRel := "skills/screenplay-normalize/references/format-adaptation.md"
	if _, err := os.Stat(mgr.diskPath(adaptRel)); err != nil {
		t.Fatalf("expected %q synced on legacy manifest upgrade: %v", adaptRel, err)
	}
	mf := readTestCustomizationManifest(t, mgr)
	if rec := mf.Resources[adaptRel]; rec.State != domainagent.CustomizationManaged {
		t.Fatalf("expected %q managed in manifest, got %+v", adaptRel, rec)
	}
	if rec := mf.Resources["skills/film-director/references/long-episode-playbook.md"]; rec.State != domainagent.CustomizationTombstone {
		t.Fatalf("expected legacy tombstoned parent skill resource marked tombstone, got %+v", rec)
	}
}

func TestAccessPolicyBlocksCustomizationsDir(t *testing.T) {
	f := newAccessFixture(t)
	custDir := filepath.Join(f.base, "data", "agent-customizations")
	skillFile := filepath.Join(custDir, "skills", "brief-structuring", "SKILL.md")
	subFile := filepath.Join(custDir, "subagents", "workspace-reviewer.md")

	for _, target := range []string{skillFile, subFile, filepath.Join(custDir, "notes.md")} {
		if _, err := f.svc.policy.ValidateRead(target); err == nil {
			t.Errorf("expected ValidateRead denied inside agent-customizations for %s", target)
		}
		if _, err := f.svc.policy.ValidateWrite(target); err == nil {
			t.Errorf("expected ValidateWrite denied inside agent-customizations for %s", target)
		}
	}
	if _, err := f.svc.policy.ValidateDir(custDir); err == nil {
		t.Errorf("expected ValidateDir denied for %s", custDir)
	}
}

func TestPromptCatalogAndSlashExpansion(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "agent-customizations")
	mgr := newCustomizationManager(dir)
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SaveSkill("disabled-skill", "Hidden", true, false, "Should not run"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SaveSkill("background-only", "Agent only", false, true, "Only agent reads"); err != nil {
		t.Fatal(err)
	}

	skillsBlock, subagentsBlock := mgr.PromptCatalogBlocks()
	if !strings.Contains(skillsBlock, "<skills>") || !strings.Contains(skillsBlock, "brief-structuring") {
		t.Fatalf("expected skills block to list brief-structuring, got:\n%s", skillsBlock)
	}
	if strings.Contains(skillsBlock, "disabled-skill") {
		t.Fatalf("disabled skill leaked into PromptCatalogBlocks:\n%s", skillsBlock)
	}
	if !strings.Contains(subagentsBlock, "<subagents>") || !strings.Contains(subagentsBlock, "workspace-reviewer") {
		t.Fatalf("expected subagents block to list workspace-reviewer, got:\n%s", subagentsBlock)
	}

	expanded := mgr.ExpandSlashInvocation("/brief-structuring Build landing page copy")
	if !strings.Contains(expanded, `<invoked_skill name="brief-structuring">`) || !strings.Contains(expanded, "Build landing page copy") {
		t.Fatalf("expected slash expansion, got:\n%s", expanded)
	}

	for _, unchanged := range []string{
		"regular message /brief-structuring",
		"/nonexistent-skill hello",
		"/disabled-skill hello",
		"/background-only hello",
	} {
		if got := mgr.ExpandSlashInvocation(unchanged); got != unchanged {
			t.Fatalf("expected prompt %q unmodified, got %q", unchanged, got)
		}
	}
}

func TestScopedMCPAndSubagentApprovalBlocking(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	ws := filepath.Join(dataDir, "agent-workspace")
	media := filepath.Join(dataDir, "media")
	profiles := filepath.Join(dataDir, "agent-profiles")
	for _, d := range []string{ws, media, profiles} {
		_ = os.MkdirAll(d, 0o700)
	}
	noteFile := filepath.Join(ws, "draft.md")
	_ = os.WriteFile(noteFile, []byte("keep me safe\n"), 0o600)

	var approvalsMu sync.Mutex
	var approvalCount int
	svc, err := New(Options{
		Repo:         newFakeRepo(),
		DataDir:      dataDir,
		WorkspaceDir: ws,
		MediaDir:     media,
		ProfilesDir:  profiles,
		Logger:       slog.New(slog.DiscardHandler),
		Workflow:     &fakeWorkflow{specs: []engine.Spec{{Type: "tool.demo", Label: "Demo"}}},
		Binaries:     fakeBinaries{},
		Preferences:  fakePrefs{},
		System:       fakeSys{dir: dataDir},
		Diagnostics:  fakeDiag{},
		OnApprovalsChanged: func(reqs []domainagent.ApprovalRequest) {
			approvalsMu.Lock()
			approvalCount += len(reqs)
			approvalsMu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	srv, err := svc.ensureMCPServer()
	if err != nil {
		t.Fatal(err)
	}

	// Register a scoped session attempting to ask for subagent_run as well as read + binaries_download.
	// subagent_run must be stripped unconditionally; unrequested tools must be absent.
	scopedToken, err := srv.registerScopedSession(
		[]string{"workspace_read_file", "binaries_download", "subagent_run"},
		subagentRunMarker{
			ID:       "sub-test-1",
			Name:     "workspace-reviewer",
			Provider: domainagent.ProviderAntigravity,
		},
	)
	if err != nil {
		t.Fatalf("registerScopedSession: %v", err)
	}
	defer srv.unregisterScopedSession(scopedToken)

	transport := &mcp.StreamableClientTransport{
		Endpoint:   srv.url,
		HTTPClient: &http.Client{Transport: bearer{scopedToken}},
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "subagent-test"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("connect scoped MCP: %v", err)
	}
	defer cs.Close()

	toolsRes, err := cs.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	listed := make(map[string]bool)
	for _, tl := range toolsRes.Tools {
		listed[tl.Name] = true
	}
	if !listed["workspace_read_file"] || !listed["binaries_download"] {
		t.Fatalf("expected whitelisted tools present, got %+v", listed)
	}
	for _, forbidden := range []string{"subagent_run", "binaries_list", "workflow_run", "workspace_write_file", "workspace_delete_file"} {
		if listed[forbidden] {
			t.Fatalf("forbidden/unwhitelisted tool %q exposed in scoped subagent MCP session", forbidden)
		}
	}

	// Reading via whitelisted tool works.
	readRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "workspace_read_file",
		Arguments: map[string]any{"path": noteFile},
	})
	if err != nil || readRes.IsError {
		t.Fatalf("workspace_read_file failed: err=%v res=%+v", err, readRes)
	}

	// Calling an approval-gated tool inside a subagent session must NOT queue approval or execute —
	// it returns approval_blocked_in_subagent instead.
	dlRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "binaries_download",
		Arguments: map[string]any{"id": "ffmpeg"},
	})
	if err != nil {
		t.Fatalf("binaries_download call error: %v", err)
	}
	var payload map[string]any
	if len(dlRes.Content) > 0 {
		if tc, ok := dlRes.Content[0].(*mcp.TextContent); ok {
			_ = json.Unmarshal([]byte(tc.Text), &payload)
		}
	}
	if payload["status"] != "approval_blocked_in_subagent" {
		t.Fatalf("expected status=approval_blocked_in_subagent, got %+v", payload)
	}
	if payload["subagent"] != "workspace-reviewer" || payload["tool"] != "binaries_download" {
		t.Fatalf("unexpected block metadata: %+v", payload)
	}
	approvalsMu.Lock()
	if approvalCount != 0 {
		t.Fatalf("expected 0 queued approvals from subagent session, got %d", approvalCount)
	}
	approvalsMu.Unlock()
}

type subagentTestTransport struct {
	mu            sync.Mutex
	onEvent       func(SessionUpdate)
	sessions      []string
	systemPrompts []string
	setModels     []string
	promptHook    func(ctx context.Context, sessionID, text string, onEvent func(SessionUpdate))
}

func (m *subagentTestTransport) Initialize(context.Context, string, string) (*InitializeResult, error) {
	return &InitializeResult{ProtocolVersion: 1}, nil
}

func (m *subagentTestTransport) Authenticate(context.Context, string) (string, error) {
	return "Google AI Pro", nil
}

func (m *subagentTestTransport) NewSession(_ context.Context, _ string, sysPrompt string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.systemPrompts = append(m.systemPrompts, sysPrompt)
	id := "sub-mock-sess"
	m.sessions = append(m.sessions, id)
	return id, nil
}

func (m *subagentTestTransport) AvailableModels() ([]domainagent.ModelOption, string) {
	return []domainagent.ModelOption{{ID: "gemini-2.5-pro", Name: "Gemini 2.5 Pro"}}, "gemini-2.5-pro"
}

func (m *subagentTestTransport) SetModel(_ context.Context, _ string, modelID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setModels = append(m.setModels, modelID)
	return nil
}

func (m *subagentTestTransport) Prompt(ctx context.Context, sessionID, text string) error {
	if m.promptHook != nil {
		m.promptHook(ctx, sessionID, text, m.onEvent)
	}
	return nil
}

func (m *subagentTestTransport) Cancel(string) error { return nil }
func (m *subagentTestTransport) Close() error        { return nil }

func TestRunSubagentStreamingGuardFallbackAndProviderFlags(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "agent-workspace")
	media := filepath.Join(base, "media")
	profiles := filepath.Join(base, "agent-profiles")
	for _, d := range []string{ws, media, profiles} {
		_ = os.MkdirAll(d, 0o700)
	}
	dummyAgy := filepath.Join(base, "agy.exe")
	dummyClaude := filepath.Join(base, "claude.exe")
	for _, p := range []string{dummyAgy, dummyClaude} {
		_ = os.WriteFile(p, []byte("stub"), 0o600)
	}

	var mu sync.Mutex
	var events []domainagent.ChatEvent
	rootMock := &subagentTestTransport{}
	subMock := &subagentTestTransport{
		promptHook: func(_ context.Context, sid, _ string, emit func(SessionUpdate)) {
			if emit == nil {
				return
			}
			emit(SessionUpdate{SessionID: sid, Kind: "tool_call", ToolCallID: "t1", Tool: "workspace_list_files"})
			emit(SessionUpdate{SessionID: sid, Kind: "tool_call_update", ToolCallID: "t1", Tool: "workspace_list_files", Status: toolStatusCompleted})
			emit(SessionUpdate{SessionID: sid, Kind: "agent_message_chunk", Text: "Findings ok.\n\n```go\nfmt.Println(\"hidden\")\n```\n\nSummary complete."})
		},
	}

	var useSubMock atomic.Bool
	svc, err := New(Options{
		Repo:         newFakeRepo(),
		DataDir:      base,
		WorkspaceDir: ws,
		MediaDir:     media,
		ProfilesDir:  profiles,
		Logger:       slog.New(slog.DiscardHandler),
		Preferences:  fakePrefs{},
		OnChatEvent: func(evt domainagent.ChatEvent) {
			mu.Lock()
			events = append(events, evt)
			mu.Unlock()
		},
		ProbeAgyAuth: func(context.Context, string, string) (domainagent.AuthState, string) {
			return domainagent.AuthAuthenticated, "Signed in as test@example.com (Google OAuth)."
		},
		ProbeClaudeAuth: func(context.Context, string, string) (domainagent.AuthState, string) {
			return domainagent.AuthUnauthenticated, ""
		},
		SpawnTransport: func(_ context.Context, _ string, _ []string, _ string, _ []string, onEvent func(SessionUpdate), _ func(error)) (Transport, error) {
			if useSubMock.Load() {
				subMock.onEvent = onEvent
				return subMock, nil
			}
			rootMock.onEvent = onEvent
			return rootMock, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	ctx := context.Background()
	if _, err := svc.SetCustomPath(ctx, domainagent.ProviderAntigravity, dummyAgy); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetCustomPath(ctx, domainagent.ProviderClaude, dummyClaude); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Connect(ctx, domainagent.ProviderAntigravity); err != nil {
		t.Fatalf("Connect antigravity: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(profiles, "antigravity", "home", ".gemini"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profiles, "antigravity", "home", ".gemini", "oauth_creds.json"), []byte(`{"token":"test"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Custom subagent requesting Claude + Claude model while Claude is unauthenticated -> must fall back
	// cleanly to active Antigravity root provider without forcing claude-sonnet-4-5 onto Gemini!
	if _, err := svc.SaveSubagent(ctx, domainagent.SubagentInfo{
		Name:        "cross-provider-sub",
		Description: "Tests fallback & guard",
		Skills:      []string{"review-checklist"},
		Tools:       []string{"workspace_list_files", "subagent_run"},
		Provider:    domainagent.ProviderClaude,
		Model:       "claude-sonnet-4-5",
		Enabled:     true,
		Body:        "Audit the workspace.",
	}); err != nil {
		t.Fatalf("SaveSubagent: %v", err)
	}

	parentTurn := newTurn("msg-parent-1", "conv-1", domainagent.ProviderAntigravity, 0, func() {}, func() {})
	parentTurn.ctx = ctx
	svc.mu.Lock()
	svc.turn = parentTurn
	svc.mu.Unlock()

	useSubMock.Store(true)
	res, err := svc.runSubagentTool(ctx, subagentRunToolInput{
		Name:    "cross-provider-sub",
		Task:    "Inspect workspace structure",
		Context: "Root conversation context",
	})
	if err != nil {
		t.Fatalf("runSubagentTool: %v", err)
	}
	if res["provider"] != domainagent.ProviderAntigravity {
		t.Fatalf("expected fallback provider antigravity, got %v", res["provider"])
	}
	outText, _ := res["output"].(string)
	if !strings.Contains(outText, "Findings ok.") || strings.Contains(outText, `fmt.Println("hidden")`) {
		t.Fatalf("expected assistant mode guard to keep prose & block fenced go code, got:\n%s", outText)
	}
	for _, sm := range subMock.setModels {
		if strings.Contains(sm, "claude") {
			t.Fatalf("incompatible claude model leaked to antigravity subagent SetModel: %v", subMock.setModels)
		}
	}
	if len(subMock.systemPrompts) == 0 || !strings.Contains(subMock.systemPrompts[0], `<skill name="review-checklist">`) {
		t.Fatalf("expected bound review-checklist skill injected in subagent prompt")
	}

	invocations := parentTurn.subagentList()
	if len(invocations) != 1 || invocations[0].Status != "done" || len(invocations[0].Tools) != 1 || invocations[0].Tools[0] != "workspace_list_files" {
		t.Fatalf("unexpected parentTurn.subagentList(): %+v", invocations)
	}

	mu.Lock()
	var sawStart, sawToolCall, sawToolResult, sawDone bool
	for _, ev := range events {
		switch ev.Type {
		case domainagent.ChatEventSubagentStart:
			sawStart = true
		case domainagent.ChatEventSubagentToolCall:
			sawToolCall = true
		case domainagent.ChatEventSubagentToolResult:
			sawToolResult = true
		case domainagent.ChatEventSubagentDone:
			sawDone = true
		}
	}
	mu.Unlock()
	if !sawStart || !sawToolCall || !sawToolResult || !sawDone {
		t.Fatalf("missing subagent lifecycle events: start=%v call=%v result=%v done=%v", sawStart, sawToolCall, sawToolResult, sawDone)
	}

	// Verify Claude/Codex/Antigravity provider runner helper isolation flags & dirs.
	claudeArgs := buildClaudeExecArgsWithTools("/tmp/mcp.json", "sys", []string{"workspace_read_file", "skill_read"})
	joinedClaude := strings.Join(claudeArgs, " ")
	if !strings.Contains(joinedClaude, "--allowedTools mcp__dezuxk__workspace_read_file,mcp__dezuxk__skill_read") {
		t.Fatalf("unexpected claude --allowedTools args: %s", joinedClaude)
	}

	codexInstr, codexCleanup, err := writeCodexEphemeralInstructions(profiles, "sub-codex-1", "Codex instructions")
	if err != nil {
		t.Fatalf("writeCodexEphemeralInstructions: %v", err)
	}
	codexArgs := buildCodexExecArgsForSubagent("http://127.0.0.1:9999/mcp", "Codex instructions", codexInstr, 30*time.Second)
	codexCleanup()
	if !strings.Contains(strings.Join(codexArgs, " "), "model_instructions_file=") || !strings.Contains(strings.Join(codexArgs, " "), "instructions-sub-codex-1.md") {
		t.Fatalf("expected ephemeral model_instructions_file in codex args: %v", codexArgs)
	}

	// Antigravity subagent in API key mode must isolate HOME and write scoped MCP bearer token.
	agyParent := filepath.Join(profiles, "antigravity")
	if err := svc.secrets.saveAgyAPIKey(agyParent, "AIza-subagent-test"); err != nil {
		t.Fatalf("saveAgyAPIKey: %v", err)
	}
	agySubRoot := filepath.Join(agyParent, "subagents", "sub-agy-1")
	envMap, isolated, agyCleanup, err := svc.secrets.prepareAgySubProfileWithLink(agyParent, agySubRoot, "http://127.0.0.1:9999/mcp", "tok-123", false)
	if err != nil {
		t.Fatalf("prepareAgySubProfileWithLink: %v", err)
	}
	if !isolated {
		t.Fatalf("expected isolated=true in API key mode")
	}
	if envMap["HOME"] == "" || !strings.Contains(envMap["HOME"], "sub-agy-1") {
		t.Fatalf("expected isolated HOME inside agy subprofile, got %+v", envMap)
	}
	subMCPCfg, err := os.ReadFile(filepath.Join(agySubRoot, "home", ".gemini", "config", "mcp_config.json"))
	if err != nil || !strings.Contains(string(subMCPCfg), "Bearer tok-123") {
		t.Fatalf("expected scoped bearer token in agy subagent mcp_config.json: err=%v body=%q", err, string(subMCPCfg))
	}
	agyCleanup()
	if _, err := os.Stat(agySubRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected agy subprofile cleaned up, stat err=%v", err)
	}

	// Subscription mode (no isolated API key, no link) shares host auth without copying tokens.
	svc.secrets.clearAgyAPIKey(agyParent)
	subEnvSub, isolatedSub, cleanupSub, err := svc.secrets.prepareAgySubProfileWithLink(agyParent, agySubRoot, "http://127.0.0.1:9999/mcp", "tok-456", false)
	if err != nil {
		t.Fatalf("prepareAgySubProfileWithLink (subscription): %v", err)
	}
	defer cleanupSub()
	if isolatedSub || len(subEnvSub) != 0 {
		t.Fatalf("expected subscription mode to use host env without isolation, got isolated=%v env=%+v", isolatedSub, subEnvSub)
	}
}

func TestFrontmatterMultilineBlockScalarsAndSlashWithAttachments(t *testing.T) {
	raw := []byte("---\nname: multiline-skill\ndescription: >-\n  First line of description\n  second line of description.\nuser-invocable: true\nenabled: true\n---\n\n# Steps\n- Follow carefully\n")
	parsed, err := parseMarkdownFrontmatter(raw)
	if err != nil {
		t.Fatalf("parseMarkdownFrontmatter multiline: %v", err)
	}
	wantDesc := "First line of description second line of description."
	if got := fmString(parsed.Fields, "description"); got != wantDesc {
		t.Fatalf("description = %q, want %q", got, wantDesc)
	}
	if !fmBool(parsed.Fields, "user-invocable", false) || !fmBool(parsed.Fields, "enabled", false) {
		t.Fatalf("expected user-invocable & enabled true, got %+v", parsed.Fields)
	}

	dir := filepath.Join(t.TempDir(), "agent-customizations")
	mgr := newCustomizationManager(dir)
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SaveSkill("seo-writer", "Write SEO hooks", true, true, "Always open with a 3-second hook."); err != nil {
		t.Fatal(err)
	}

	attachedPrompt := "[attached_file name=\"draft.txt\" kind=\"text\" format=\"txt\" path=\"C:/tmp/draft.txt\"]\nPreview:\nHello world\n[/attached_file]\n\n/seo-writer Polish this intro"
	expanded := mgr.ExpandSlashInvocation(attachedPrompt)
	if !strings.Contains(expanded, `<invoked_skill name="seo-writer">`) {
		t.Fatalf("expected slash skill expanded with attachment prefix, got:\n%s", expanded)
	}
	if !strings.Contains(expanded, "[attached_file name=\"draft.txt\"") || !strings.Contains(expanded, "Polish this intro") {
		t.Fatalf("expected attachment and user text preserved, got:\n%s", expanded)
	}
}

func TestSaveSkillInvalidatesActiveCLISessionAndAppliesImmediately(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "codex.exe")
	if err := os.WriteFile(exe, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo := newFakeRepo()
	ctx := context.Background()

	var mu sync.Mutex
	var sawResume []string
	var prompts []string
	var sysPrompts []string
	done := make(chan struct{}, 8)

	var svc *Service
	var err error
	svc, err = New(Options{
		Repo: repo, DataDir: dir, WorkspaceDir: filepath.Join(dir, "ws"), MediaDir: filepath.Join(dir, "media"),
		ProfilesDir: filepath.Join(dir, "profiles"), Logger: slog.New(slog.DiscardHandler),
		OnChatEvent: func(e domainagent.ChatEvent) {
			if e.Type == domainagent.ChatEventDone || e.Type == domainagent.ChatEventError {
				done <- struct{}{}
			}
		},
		ProbeCodexAuth: func(context.Context, string, string) (domainagent.AuthState, string) {
			return domainagent.AuthAuthenticated, "test"
		},
		RunCodexTurn: func(turnCtx context.Context, _, _, _, _, _, _, prompt string) error {
			mu.Lock()
			cur := svc.cliSessionFor(domainagent.ProviderCodex)
			sawResume = append(sawResume, cur)
			prompts = append(prompts, prompt)
			sysPrompts = append(sysPrompts, svc.systemPrompt(turnCtx, domainagent.ProviderCodex))
			mu.Unlock()
			svc.setCLISession(domainagent.ProviderCodex, "thread-codex-1")
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	if _, err := svc.SetCustomPath(ctx, domainagent.ProviderCodex, exe); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Connect(ctx, domainagent.ProviderCodex); err != nil {
		t.Fatal(err)
	}

	send := func(q string) {
		t.Helper()
		if _, _, err := svc.SendPrompt(ctx, q); err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("turn timed out")
		}
	}

	send("Hello first turn")
	// Add a brand-new custom skill while the conversation & CLI session are active.
	if _, err := svc.SaveSkill(ctx, "viral-hook", "Craft viral short hooks", true, true, "Start with curiosity gap."); err != nil {
		t.Fatalf("SaveSkill: %v", err)
	}
	send("Now apply my new hook rules")

	mu.Lock()
	defer mu.Unlock()
	if len(sawResume) != 2 {
		t.Fatalf("expected 2 turns, got %d", len(sawResume))
	}
	if sawResume[1] != "" {
		t.Fatalf("expected stale CLI session cleared after SaveSkill, got resumed=%q", sawResume[1])
	}
	if !strings.Contains(prompts[1], "[Recent conversation]") {
		t.Fatalf("expected conversation history replayed on fresh session after skill change, got:\n%s", prompts[1])
	}
	if !strings.Contains(sysPrompts[1], "viral-hook") || !strings.Contains(sysPrompts[1], "Craft viral short hooks") {
		t.Fatalf("expected newly saved custom skill in system prompt on next turn, got:\n%s", sysPrompts[1])
	}

	// Verify skill_read MCP tool accepts a leading slash (e.g. "/viral-hook").
	mcpSrv, err := svc.ensureMCPServer()
	if err != nil {
		t.Fatal(err)
	}
	transport := &mcp.StreamableClientTransport{
		Endpoint:   mcpSrv.url,
		HTTPClient: &http.Client{Transport: bearer{mcpSrv.token}},
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "skill-test"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "skill_read",
		Arguments: map[string]any{"name": "/viral-hook"},
	})
	if err != nil || res.IsError {
		t.Fatalf("skill_read with leading slash failed: err=%v res=%+v", err, res)
	}
	if len(res.Content) == 0 {
		t.Fatal("expected content from skill_read")
	}
	tc, _ := res.Content[0].(*mcp.TextContent)
	if tc == nil || !strings.Contains(tc.Text, "Start with curiosity gap.") {
		t.Fatalf("unexpected skill_read response: %+v", res.Content)
	}
}
