package policy

import (
	"io/fs"
	"maps"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// One representative per category keeps large vendoring changes readable.
// The category order is part of the result, independent of Git's path order.
const (
	supplyDependencies = iota
	supplyRegistry
	supplyAutomation
	supplyVendor
	supplyKinds
)

var supplyRules = [supplyKinds]Failure{
	supplyDependencies: {
		Name:   "Dependency manifests and locks",
		Reason: "Human review required. Verify each changed dependency, publisher and checksum against an independent upstream source.",
	},
	supplyRegistry: {
		Name:   "Package registry configuration",
		Reason: "Human review required. Check registry addresses, mirrors and package scope routing against independently approved sources.",
	},
	supplyAutomation: {
		Name:   "Build and release automation",
		Reason: "Human review required. Verify action publishers, build tools, container image digests and release provenance independently.",
	},
	supplyVendor: {
		Name:   "Vendored code and submodules",
		Reason: "Human review required. Compare imported files and submodule revisions with the intended upstream source and verify their provenance.",
	},
}

// SupplyChain returns mandatory manual checks for changed supply-chain inputs.
// Include removed paths and both names of a move. No authors, file contents or
// companion changes can satisfy these checks. Results are plain text.
//
// Work is linear in the path list and its bytes. State is bounded independently
// of the number of paths. Do not sort or otherwise modify the caller's slice.
func SupplyChain(paths []string) []Failure {
	return SupplyChainWithGitlinks(paths, nil)
}

// SupplyChainWithGitlinks adds verified Git mode information to the path
// rules. gitlinks is the subset of paths with mode 160000 on either side.
// An empty entry indicates an undisplayable pointer in a partial diff.
// A custom location needs the same manual check as a conventional one.
func SupplyChainWithGitlinks(paths, gitlinks []string) []Failure {
	return SupplyChainWithScripts(paths, gitlinks, nil)
}

// ScriptEdit is an exact classification of immutable package.json blobs.
// The zero value and unknown values carry no proof.
type ScriptEdit uint8

const (
	ScriptAutomation ScriptEdit = iota + 1
	RemovedTestInputs
)

// SupplyChainWithScripts preserves directory and mode checks independently
// of the classification of a package manifest itself.
func SupplyChainWithScripts(paths, gitlinks []string, scriptOnly map[string]ScriptEdit) []Failure {
	if len(scriptOnly) != 0 && len(gitlinks) != 0 {
		// A submodule pointer cannot have two regular manifest blobs.
		scriptOnly = maps.Clone(scriptOnly)
		for _, name := range gitlinks {
			delete(scriptOnly, name)
		}
	}
	var first [supplyKinds]string
	invalid := false
	for _, name := range paths {
		hits, ok := supplyPath(name)
		if !ok {
			invalid = true
			continue
		}
		if hits[supplyDependencies] && path.Base(name) == "package.json" {
			switch scriptOnly[name] {
			case ScriptAutomation:
				hits[supplyDependencies] = false
				hits[supplyAutomation] = true
			case RemovedTestInputs:
				hits[supplyDependencies] = false
			}
		}
		for i, hit := range hits {
			if hit && (first[i] == "" || name < first[i]) {
				first[i] = name
			}
		}
	}
	for _, name := range gitlinks {
		if name == "" {
			continue
		}
		if _, ok := supplyPath(name); !ok {
			invalid = true
			continue
		}
		if first[supplyVendor] == "" || name < first[supplyVendor] {
			first[supplyVendor] = name
		}
	}
	out := []Failure{}
	if invalid {
		out = append(out, Failure{
			Name:   "Invalid changed path",
			Reason: "Human review required. A changed path cannot be displayed safely. Verify the full change list, including removals and renames.",
		})
	}
	for i, name := range first {
		check := supplyRules[i]
		if i == supplyVendor && len(gitlinks) > 0 {
			// Keep the warning even if every example path was unsafe.
			check.Reason = "Human review required. Submodule contents are external and were not inspected. Verify each changed revision and imported file against the intended upstream source."
		} else if name == "" {
			continue
		}
		check.Path = supplyDisplay(name)
		out = append(out, check)
	}
	return out
}

// Never clean or resolve a path. Malformed input requires a separate check
// without copying its bytes to the report.
func supplyPath(name string) (hits [supplyKinds]bool, ok bool) {
	if len(name) > 4096 || name == "." || !fs.ValidPath(name) ||
		(len(name) >= 2 && name[1] == ':' && unicode.IsLetter(rune(name[0]))) {
		return hits, false
	}
	for _, r := range name {
		if r == '\\' || !unicode.IsPrint(r) {
			return hits, false
		}
	}

	var parent string
	var requirements, automation bool
	remaining := strings.ToLower(name)
	for {
		part, tail, dir := strings.Cut(remaining, "/")
		if strings.HasPrefix(part, " ") || strings.HasSuffix(part, " ") {
			return hits, false
		}
		if !dir {
			if kind := supplyFile(part, parent, requirements, automation); kind >= 0 {
				hits[kind] = true
			}
			return hits, true
		}
		switch part {
		case "vendor", "vendors", "vendored", "third_party", "third-party", "thirdparty", "submodules", "node_modules", "pods":
			hits[supplyVendor] = true
		case "requirements", "constraints":
			requirements = true
		case ".circleci", ".buildkite", ".devcontainer", ".azure-pipelines", ".woodpecker", ".husky":
			hits[supplyAutomation] = true
		case "ci", "build", "deploy", "deployment", "deployments", "infra", "k8s", "kubernetes",
			"docker", "containers", "helm", "charts", "ansible", "packaging":
			automation = true
		}
		switch parent {
		case ".github", ".gitea", ".forgejo":
			if part == "workflows" || part == "actions" {
				hits[supplyAutomation] = true
			}
		case ".gitlab":
			if part == "ci" {
				hits[supplyAutomation] = true
			}
		case "gradle", ".mvn":
			if part == "wrapper" {
				hits[supplyAutomation] = true
			}
		case ".yarn":
			switch part {
			case "cache", "releases", "plugins", "patches":
				hits[supplyVendor] = true
			}
		}
		parent, remaining = part, tail
	}
}

// Conventions are matched at component boundaries, including in nested projects.
// Avoid generic extensions like .lock, .json and .yaml outside a known context.
func supplyFile(name, parent string, requirements, automation bool) int {
	switch name {
	case "package.json", "package-lock.json", "npm-shrinkwrap.json", "yarn.lock",
		"pnpm-lock.yaml", "pnpm-lock.yml", "pnpm-workspace.yaml", "bun.lock", "bun.lockb",
		".pnp.cjs", ".pnp.loader.mjs", "rush.json", "lerna.json",
		"deno.json", "deno.jsonc", "deno.lock", "jsr.json", "jsr.jsonc", "bower.json",
		"pyproject.toml", "poetry.lock", "pipfile", "pipfile.lock", "uv.lock", "pdm.lock",
		"setup.cfg", "setup.py", "environment.yml", "environment.yaml", "conda-lock.yml", "conda-lock.yaml",
		"go.mod", "go.sum", "go.work", "go.work.sum", "gopkg.toml", "gopkg.lock", "glide.yaml", "glide.lock",
		"cargo.toml", "cargo.lock", "rust-toolchain", "rust-toolchain.toml",
		"pom.xml", "ivy.xml", "gradle.lockfile", "gradle.properties", "verification-metadata.xml",
		"packages.config", "packages.lock.json", "directory.packages.props", "global.json",
		"gemfile", "gemfile.lock", "gems.rb", "gems.locked", "composer.json", "composer.lock",
		"package.swift", "package.resolved", "podfile", "podfile.lock", "cartfile", "cartfile.resolved",
		"pubspec.yaml", "pubspec.lock", "pubspec_overrides.yaml", "mix.exs", "mix.lock",
		"rebar.config", "rebar.lock", "deps.edn", "project.clj", "stack.yaml", "stack.yaml.lock",
		"cabal.project", "cabal.project.freeze", "conanfile.py", "conanfile.txt", "conan.lock",
		"vcpkg.json", "flake.nix", "flake.lock", "manifest.toml", "project.toml", "renv.lock",
		"chart.yaml", "chart.lock", "requirements.yaml", ".terraform.lock.hcl", "module.bazel", "module.bazel.lock":
		return supplyDependencies
	case ".npmrc", "npmrc", ".yarnrc", ".yarnrc.yml", ".yarnrc.yaml", "bunfig.toml",
		".pypirc", "pip.conf", "pip.ini", "poetry.toml", "uv.toml", "pdm.toml", ".condarc",
		"nuget.config", ".gemrc", "vcpkg-configuration.json", ".terraformrc", "terraform.rc":
		return supplyRegistry
	case ".gitmodules":
		return supplyVendor
	case "action.yaml", "action.yml", ".gitlab-ci.yml", ".gitlab-ci.yaml", ".travis.yml",
		".pre-commit-config.yaml", ".pre-commit-hooks.yaml", "lefthook.yml",
		"bitbucket-pipelines.yml", "appveyor.yml", ".appveyor.yml", ".woodpecker.yml",
		".goreleaser.yaml", ".goreleaser.yml", "renovate.json", "renovate.json5", ".renovaterc", ".renovaterc.json", ".renovaterc.json5",
		"makefile", "gnumakefile", "rakefile", "justfile", "cmakelists.txt", "meson.build",
		"build", "build.bazel", "workspace", "workspace.bazel", ".bazelrc", "build.rs",
		"gradlew", "gradlew.bat", "mvnw", "mvnw.cmd", "directory.build.props", "directory.build.targets",
		".pnpmfile.cjs", ".pnpmfile.mjs", ".dockerignore", "devcontainer.json", ".devcontainer.json",
		"docker-bake.hcl", "docker-bake.json", "earthfile", "procfile", "terragrunt.hcl",
		"kustomization.yaml", "kustomization.yml", "netlify.toml", "vercel.json", "wrangler.toml":
		return supplyAutomation
	}
	if name == "config" && (parent == ".cargo" || parent == ".bundle") ||
		name == "config.toml" && parent == ".cargo" ||
		name == "config.json" && parent == ".docker" ||
		name == "settings.xml" && (parent == ".m2" || parent == ".mvn") {
		return supplyRegistry
	}
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	switch ext {
	case ".csproj", ".fsproj", ".vbproj", ".vcxproj", ".nuspec", ".gradle", ".sbt", ".gemspec",
		".podspec", ".cabal", ".opam", ".lockfile":
		return supplyDependencies
	case ".in", ".txt", ".pip":
		if requirements || supplyVariant(stem, "requirements") || supplyVariant(stem, "constraints") ||
			strings.HasSuffix(stem, "-requirements") || strings.HasSuffix(stem, "_requirements") {
			return supplyDependencies
		}
	case ".tf", ".tfvars", ".mk", ".cmake", ".bzl", ".dockerfile", ".containerfile", ".dockerignore":
		return supplyAutomation
	case ".yml", ".yaml":
		if automation || supplyVariant(stem, "compose") || supplyVariant(stem, "docker-compose") ||
			supplyVariant(stem, "azure-pipelines") || supplyVariant(stem, "taskfile") ||
			supplyVariant(stem, "pulumi") || stem == "buildspec" || stem == "cloudbuild" ||
			stem == "skaffold" || stem == "serverless" || stem == "dependabot" && parent == ".github" {
			return supplyAutomation
		}
	case ".json":
		if automation || strings.HasSuffix(stem, ".tf") || strings.HasSuffix(stem, ".tfvars") {
			return supplyAutomation
		}
	case ".sh", ".bash", ".ps1", ".cmd", ".bat", ".py", ".rb", ".js", ".mjs", ".cjs", ".ts":
		if automation || stem == "build" || stem == "release" || stem == "deploy" ||
			stem == "publish" || stem == "install" || stem == "bootstrap" || stem == "ci" ||
			parent == "scripts" && (supplyVariant(stem, "build") || supplyVariant(stem, "deploy") ||
				supplyVariant(stem, "publish") || supplyVariant(stem, "release")) {
			return supplyAutomation
		}
	case ".md", ".mdx", ".rst":
		return -1
	}
	if strings.HasSuffix(name, ".gradle.kts") || strings.HasSuffix(name, ".versions.toml") {
		return supplyDependencies
	}
	if supplyVariant(name, "dockerfile") || supplyVariant(name, "containerfile") ||
		supplyVariant(name, "jenkinsfile") || supplyVariant(name, "makefile") {
		return supplyAutomation
	}
	return -1
}

func supplyVariant(s, base string) bool {
	rest, ok := strings.CutPrefix(s, base)
	return ok && (rest == "" || rest[0] == '.' || rest[0] == '-' || rest[0] == '_')
}

// Retain both the project prefix and the leaf that triggered the review.
func supplyDisplay(s string) string {
	const limit = 512
	if len(s) <= limit {
		return strings.Clone(s)
	}
	left := 192
	for !utf8.RuneStart(s[left]) {
		left--
	}
	right := len(s) - (limit - len("…") - left)
	for !utf8.RuneStart(s[right]) {
		right++
	}
	return s[:left] + "…" + s[right:]
}
