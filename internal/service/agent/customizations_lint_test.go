package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	domainagent "app/internal/domain/agent"
	domainstudio "app/internal/domain/studio"
)

func TestCustomizationsSSOTLint(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "agent-customizations")
	mgr := newCustomizationManager(dir)
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatalf("EnsureSynced: %v", err)
	}

	snap, err := mgr.Snapshot(nil)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	skillSet := make(map[string]domainagent.SkillInfo, len(snap.Skills))
	for _, sk := range snap.Skills {
		skillSet[sk.Name] = sk
		if err := validateCustomizationSlug(sk.Name); err != nil {
			t.Errorf("invalid skill slug %q: %v", sk.Name, err)
		}
		if strings.TrimSpace(sk.Description) == "" {
			t.Errorf("skill %q missing description", sk.Name)
		}
		// Ensure explicit frontmatter keys exist in the embedded source file.
		raw, err := embeddedCustomizationsFS.ReadFile(customizationsRootEmbed + "/skills/" + sk.Name + "/SKILL.md")
		if err != nil {
			t.Fatalf("read embedded SKILL.md for %q: %v", sk.Name, err)
		}
		parsed, err := parseMarkdownFrontmatter(raw)
		if err != nil {
			t.Fatalf("parse frontmatter for %q: %v", sk.Name, err)
		}
		if _, ok := parsed.Fields["user-invocable"]; !ok {
			t.Errorf("skill %q frontmatter missing explicit user-invocable", sk.Name)
		}
		if _, ok := parsed.Fields["enabled"]; !ok {
			t.Errorf("skill %q frontmatter missing explicit enabled", sk.Name)
		}
		// Guard against skill bloat creeping back in.
		if len(sk.Body) > 4500 {
			t.Errorf("skill %q body is %d bytes (limit 4500); move deep details to references/", sk.Name, len(sk.Body))
		}
	}

	// Ensure every subagent references existing enabled skills and stays compact.
	for _, sa := range snap.Subagents {
		for _, skName := range sa.Skills {
			sk, ok := skillSet[skName]
			if !ok || !sk.Enabled {
				t.Errorf("subagent %q binds missing/disabled skill %q", sa.Name, skName)
			}
		}
		if len(sa.Body) > 2500 {
			t.Errorf("subagent %q body is %d bytes (limit 2500); rely on bound skills instead of duplicating them", sa.Name, len(sa.Body))
		}
	}

	// Verify all skill_read(name="...", resource="...") targets exist in the synced directory.
	reSkillRead := regexp.MustCompile(`skill_read\(\s*name\s*=\s*"([^"]+)"\s*,\s*resource\s*=\s*"([^"]+)"\s*\)`)
	checkRefs := func(source, text string) {
		for _, m := range reSkillRead.FindAllStringSubmatch(text, -1) {
			name, res := m[1], m[2]
			if _, _, err := mgr.ReadSkill(name, res); err != nil {
				t.Errorf("%s references missing skill_read(name=%q, resource=%q): %v", source, name, res, err)
			}
		}
	}
	for _, sk := range snap.Skills {
		checkRefs("skill:"+sk.Name, sk.Body)
		for _, res := range sk.Resources {
			_, content, err := mgr.ReadSkill(sk.Name, res)
			if err != nil {
				t.Errorf("read resource %s/%s: %v", sk.Name, res, err)
				continue
			}
			checkRefs("resource:"+sk.Name+"/"+res, content)
		}
	}
	for _, sa := range snap.Subagents {
		checkRefs("subagent:"+sa.Name, sa.Body)
	}

	// Verify canonical SSOT phrases live only in shared contracts, not duplicated in skills or subagents.
	ssotPhrases := []string{
		"plain solid neutral light-gray studio background",
		"neck down WITHOUT head",
		"NEVER put both narration_text and dialogues on the same shot",
		"NEVER set both narrations and dialogues on the same beat",
	}
	for _, phrase := range ssotPhrases {
		for _, sk := range snap.Skills {
			if strings.Contains(sk.Body, phrase) {
				t.Errorf("SSOT phrase %q duplicated in skill %q; reference shared contract instead", phrase, sk.Name)
			}
		}
		for _, sa := range snap.Subagents {
			if strings.Contains(sa.Body, phrase) {
				t.Errorf("SSOT phrase %q duplicated in subagent %q; rely on bound skills/shared contract", phrase, sa.Name)
			}
		}
	}
}

func TestSharedContractsSyncReadAndTraversalGuard(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "agent-customizations")
	mgr := newCustomizationManager(dir)
	if err := mgr.EnsureSynced(); err != nil {
		t.Fatalf("EnsureSynced: %v", err)
	}

	// Shared contracts must NOT leak into the Tier-1 <skills> catalog.
	skillsBlock, _ := mgr.PromptCatalogBlocks()
	if strings.Contains(skillsBlock, "- shared") {
		t.Fatalf("shared contracts must not appear in <skills> catalog:\n%s", skillsBlock)
	}

	// Read list & each shared contract.
	info, _, err := mgr.ReadSkill("shared", "")
	if err != nil {
		t.Fatalf("ReadSkill(shared, \"\"): %v", err)
	}
	expected := domainstudio.SharedContractFiles()
	if len(info.Resources) != len(expected) {
		t.Fatalf("expected %d shared contracts, got %v", len(expected), info.Resources)
	}
	for name, want := range expected {
		_, got, err := mgr.ReadSkill("shared", name)
		if err != nil {
			t.Fatalf("ReadSkill(shared, %q): %v", name, err)
		}
		if strings.TrimSpace(got) != strings.TrimSpace(want) {
			t.Fatalf("shared contract %q content mismatch", name)
		}
		diskPath := filepath.Join(dir, "shared", name)
		if _, err := os.Stat(diskPath); err != nil {
			t.Fatalf("expected shared contract on disk %q: %v", diskPath, err)
		}
	}

	// Block path traversal.
	if _, _, err := mgr.ReadSkill("shared", "../skills/film-director/SKILL.md"); err == nil {
		t.Fatal("expected traversal attempt in shared/ to fail")
	}
}
