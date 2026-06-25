package resumevariants

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// roleFileTemplate is the role resume .tex filename pattern resume-variants
// uses (e.g. resume/en/gary_henry_go_backend_engineer_resume.tex). The role
// name (a ROLES entry) is the only varying part, so a Variant's Name is also
// the stem its file — and its make target — are named after.
const roleFileTemplate = "gary_henry_%s_resume.tex"

// DefaultLang is the canonical language subfolder Nomi reads role files from
// (resume/<lang>/). resume-variants files each role and project once per
// language (en, fr, ...); a role file's \input paths carry their own language,
// so reading one role-file subfolder yields exactly one complete record per
// Variant with no duplicates and no half-translated headers. See ListVariants
// for the full rationale.
const DefaultLang = "en"

// Service reads resume-variants role + project metadata straight off the
// filesystem. It owns no state and persists nothing: a call to ListVariants
// re-reads the configured checkout every time. This is the single cross-project
// coupling point agreed in CONTEXT.md — nothing else in Nomi touches
// resume-variants' path directly.
type Service struct {
	root string // path to the resume-variants checkout root (the dir containing resume/)
	lang string // language subfolder whose role files are read (e.g. "en"); one record per role
}

// NewService builds a service over the given resume-variants checkout root,
// reading the canonical language subfolder (DefaultLang). See NewServiceLang to
// read a different language.
func NewService(root string) *Service { return NewServiceLang(root, DefaultLang) }

// NewServiceLang builds a service that reads the given language subfolder's role
// files (e.g. "en" or "fr") from the checkout. Most callers want NewService;
// this exists so the canonical language is overridable
// (NOMI_RESUME_VARIANTS_LANG) for when another language's role files are
// complete.
func NewServiceLang(root, lang string) *Service {
	if lang == "" {
		lang = DefaultLang
	}
	return &Service{root: root, lang: lang}
}

// ListVariants returns one Variant per entry in resume/Makefile's ROLES, each
// carrying its constituent Projects' parsed metadata, resolved in three steps:
//
//  1. Read the canonical list of real, buildable Variants from
//     resume/Makefile's ROLES (not by scanning role .tex files — a role can
//     exist as a file while deliberately left out of ROLES because its Projects
//     aren't real yet; reading ROLES makes that exclusion mechanical).
//  2. For each role, read its resume/<lang>/gary_henry_<role>_resume.tex file
//     and discover the Projects it \inputs (only \input{projects/...} lines;
//     \input{preamble}, \input{sections/...} are not Projects).
//  3. For each \input Project, parse its Metadata Header from
//     resume/<input-path>.tex.
//
// Why one language: a role file's \input paths carry their own language
// (projects/.../en/...), so reading the <lang> role-file subfolder yields the
// matching-language Projects with no duplicates and no half-translated headers.
//
// A checkout with no resume/ directory yields a clear "not found" error (a
// misconfigured NOMI_RESUME_VARIANTS_PATH is obvious rather than silently
// returning []). A ROLES entry whose role file is missing, a \input that points
// at a missing project file, or any malformed Project header yields a clear
// error naming the file — ListVariants never returns a silently partial list:
// the first bad file aborts the read.
func (s *Service) ListVariants(ctx context.Context) ([]Variant, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// The checkout root must contain resume/; otherwise the path is
	// misconfigured (not just empty) — surface a clear "not found" so a wrong
	// NOMI_RESUME_VARIANTS_PATH is obvious rather than silently returning [].
	resumeDir := filepath.Join(s.root, "resume")
	info, err := os.Stat(resumeDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf(
				"resume-variants checkout not found at %s "+
					"(is NOMI_RESUME_VARIANTS_PATH pointing at the checkout root, the dir containing resume/?)",
				s.root,
			)
		}
		return nil, fmt.Errorf("stat %s: %w", resumeDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("resume-variants checkout path is not a directory: %s", resumeDir)
	}

	// ROLES is the source of truth for which Variants are real and buildable.
	roles, err := s.readRoles()
	if err != nil {
		return nil, err
	}

	out := make([]Variant, 0, len(roles))
	for _, role := range roles {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		projects, err := s.resolveProjects(ctx, role)
		if err != nil {
			return nil, err
		}
		out = append(out, Variant{Name: role, Projects: projects})
	}
	return out, nil
}

// readRoles parses the ROLES assignment out of resume/Makefile. A missing
// Makefile (or a missing ROLES assignment) is a clear error: without ROLES Nomi
// cannot know which Variants are real.
func (s *Service) readRoles() ([]string, error) {
	makefile := filepath.Join(s.root, "resume", "Makefile")
	content, err := os.ReadFile(makefile)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf(
				"resume-variants: resume/Makefile not found at %s "+
					"(is NOMI_RESUME_VARIANTS_PATH pointing at the checkout root?)",
				relPath(s.root, makefile),
			)
		}
		return nil, fmt.Errorf("read %s: %w", relPath(s.root, makefile), err)
	}
	roles, err := parseRoles(string(content))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", relPath(s.root, makefile), err)
	}
	return roles, nil
}

// resolveProjects reads the role's resume file, extracts its \input project
// paths, and parses each referenced Project's Metadata Header. A ROLES entry
// whose role file is missing, a \input to a missing project, or a malformed
// header each abort with a checkout-relative path so the caller can find and fix
// it. The returned Projects are in \input order.
func (s *Service) resolveProjects(ctx context.Context, role string) ([]Project, error) {
	roleFile := filepath.Join(s.root, "resume", s.lang, fmt.Sprintf(roleFileTemplate, role))
	content, err := os.ReadFile(roleFile)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf(
				"resume-variants: role %q is listed in ROLES but its file %s is missing",
				role, relPath(s.root, roleFile),
			)
		}
		return nil, fmt.Errorf("read %s: %w", relPath(s.root, roleFile), err)
	}

	inputPaths := parseRoleInputs(string(content))
	projects := make([]Project, 0, len(inputPaths))
	for _, in := range inputPaths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// \input paths are resume/-relative (e.g. projects/systems/en/rest_api_platform);
		// the project file lives at resume/<path>.tex under the checkout root.
		projectFile := filepath.Join(s.root, "resume", in+".tex")
		pcontent, err := os.ReadFile(projectFile)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf(
					"resume-variants: role %q \\inputs %s but the file %s is missing",
					role, in, relPath(s.root, projectFile),
				)
			}
			return nil, fmt.Errorf("read %s: %w", relPath(s.root, projectFile), err)
		}
		p, perr := parseHeader(pcontent)
		if perr != nil {
			return nil, fmt.Errorf("%s: %w", relPath(s.root, projectFile), perr)
		}
		projects = append(projects, p)
	}
	return projects, nil
}

// relPath returns path relative to the checkout root, slash-separated, for
// readable error messages. It falls back to the raw path if a relative path
// cannot be computed.
func relPath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}
