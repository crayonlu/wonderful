package wfskill

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// builtinSkill is one compile-time curated skill.
type builtinSkill struct {
	Name        string
	Description string
	When        string
	Body        string
}

// builtins is the curated set; a plugin adds skills here, users override by name.
var builtins = []builtinSkill{
	{
		Name:        "review",
		Description: "Check a change for correctness, security and scope before it lands.",
		When:        "the diff touches behaviour, security-sensitive code, or public interfaces",
		Body: `# review

1. Read the whole diff before commenting; do not review from the summary alone.
2. Check correctness first: does the change do what it claims, in every branch?
3. Check security second: injection, secrets in output, unsafe path or command use.
4. Check scope third: does it change anything the task did not ask for?
5. Report findings ordered by severity with file:line. Say when the change is clean.`,
	},
	{
		Name:        "release",
		Description: "Write release notes and run the release checklist for a harness build.",
		When:        "a part reaches its acceptance bar and is about to be committed and pushed",
		Body: `# release

1. State what changed, why, how it was verified, and any limits.
2. List the acceptance criteria that are green and the ones still blocked.
3. Never claim SOTA-verified without evidence; use SOTA-design otherwise.
4. Do not commit generated artefacts, credentials or scratch files.`,
	},
}

func (s *Store) discoverBuiltin(out map[string]SkillSummary) []error {
	var errs []error
	for _, b := range builtins {
		raw := skillRaw(b.Name, b.Description, b.When, b.Body)
		fm, _, _, err := ParseSkill([]byte(raw))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out[b.Name] = SkillSummary{
			Name: fm.Name, Description: fm.Description, When: fm.When,
			Path: "builtin://" + b.Name, Origin: OriginBuiltin, Sha256: sha256Hex([]byte(raw)),
		}
	}
	return errs
}

// skillRaw renders a SKILL.md document for a builtin.
func skillRaw(name, description, when, body string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\nwhen: " + when +
		"\n---\n\n" + body + "\n"
}

// discoverRoot walks one root, applying the pi rule: a directory containing
// SKILL.md is a leaf and is not descended into.
func (s *Store) discoverRoot(dir string, origin Origin, out map[string]SkillSummary) []error {
	var errs []error
	var walk func(path string, depth int)
	walk = func(path string, depth int) {
		entries, err := os.ReadDir(path)
		if err != nil {
			if !os.IsNotExist(err) {
				errs = append(errs, skillErrf("cannot read skill dir %s: %v", path, err))
			}
			return
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			sub := filepath.Join(path, name)
			file := filepath.Join(sub, "SKILL.md")
			if info, err := os.Stat(file); err == nil && !info.IsDir() {
				raw, err := os.ReadFile(file)
				if err != nil {
					errs = append(errs, skillErrf("cannot read %s: %v", file, err))
					continue
				}
				sum := sha256Hex(raw)
				fm, _, _, err := ParseSkill(raw)
				if err != nil {
					errs = append(errs, err)
					continue
				}
				canonical, cerr := filepath.EvalSymlinks(sub)
				if cerr != nil {
					canonical = sub
				}
				prev, ok := out[fm.Name]
				if ok && prev.Origin.Rank() >= origin.Rank() {
					continue
				}
				out[fm.Name] = SkillSummary{
					Name: fm.Name, Description: fm.Description, When: fm.When,
					Path: filepath.Join(canonical, "SKILL.md"), Origin: origin, Sha256: sum,
				}
				continue
			}
			if depth < s.cfg.MaxWalkDepth {
				walk(sub, depth+1)
			}
		}
	}
	walk(dir, 0)
	return errs
}

// projectRoots returns the .wf/skills dirs from cwd up to the git root.
func (s *Store) projectRoots(cwd string) []string {
	var roots []string
	dir := cwd
	for {
		roots = append(roots, filepath.Join(dir, ".wf", "skills"))
		if s.cfg.ProjectRootScope == "git-root" && hasGit(dir) {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return roots
}

func hasGit(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return false
	}
	return true
}

// discoverAll merges every origin with the documented precedence.
func (s *Store) discoverAll() ([]SkillSummary, []error) {
	byName := map[string]SkillSummary{}
	var errs []error
	errs = append(errs, s.discoverBuiltin(byName)...)

	user := userRoot(firstProjectUserRoot(s.cfg.Roots))
	if user != "" {
		errs = append(errs, s.discoverRoot(user, OriginUser, byName)...)
	}
	for _, root := range s.projectRoots(s.cwd) {
		errs = append(errs, s.discoverRoot(root, OriginProject, byName)...)
	}
	errs = append(errs, s.applyOverrides(byName)...)

	out := make([]SkillSummary, 0, len(byName))
	for _, sum := range byName {
		out = append(out, sum)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, errs
}

// applyOverrides swaps a discovered skill for an explicit file.
func (s *Store) applyOverrides(byName map[string]SkillSummary) []error {
	var errs []error
	for name, target := range s.cfg.Overrides {
		path := userRoot(target)
		raw, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, skillErrf("cannot read skill override %s: %v", target, err))
			continue
		}
		fm, _, _, err := ParseSkill(raw)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if fm.Name != name {
			errs = append(errs, skillErrf("override for %q declares name %q", name, fm.Name))
			continue
		}
		byName[name] = SkillSummary{
			Name: fm.Name, Description: fm.Description, When: fm.When,
			Path: path, Origin: OriginProject, Sha256: sha256Hex(raw),
		}
	}
	return errs
}

// firstProjectUserRoot picks the user root from the configured roots list.
func firstProjectUserRoot(roots []string) string {
	for _, r := range roots {
		if strings.Contains(r, "~") || strings.HasPrefix(r, "/") {
			return r
		}
	}
	if len(roots) > 0 {
		return roots[0]
	}
	return ""
}

// discoverKey separates caches when the working directory changes.
func (s *Store) discoverKey() string { return s.cwd + "|" + strings.Join(s.cfg.Roots, ",") }
