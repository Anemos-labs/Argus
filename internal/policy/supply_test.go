package policy

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSupplyChainInputs(t *testing.T) {
	groups := []struct{ name, paths string }{
		{"Dependency manifests and locks", `
            package.json lock/package-lock.json ui/npm-shrinkwrap.json pnpm-lock.yaml pnpm-workspace.yaml
            npm/YARN.LOCK bun.lock bun.lockb client/deno.jsonc deno.lock .pnp.cjs
            service/requirements.txt requirements-dev.txt requirements.test.in test-requirements.txt
            requirements/production.txt python/constraints/windows.in constraints-ci.txt setup.py setup.cfg
            src/pyproject.toml Pipfile Pipfile.lock poetry.lock uv.lock pdm.lock environment.yaml conda-lock.yml
            go.mod Go.Sum go.work go.work.sum sdk/Gopkg.toml rust/Cargo.toml Cargo.lock rust-toolchain.toml
            app/pom.xml build.gradle android/settings.gradle.kts gradle/libs.versions.toml gradle.lockfile
            dotnet/App.csproj App.vbproj Library.fsproj packages.lock.json Directory.Packages.props
            Gemfile Gemfile.lock example.gemspec composer.json composer.lock Package.swift Package.resolved
            podfile.lock pubspec.lock mix.lock rebar.config deps.edn cabal.project.freeze
            conanfile.txt vcpkg.json flake.lock Chart.yaml .terraform.lock.hcl MODULE.bazel.lock
        `},
		{"Package registry configuration", `
            .npmrc client/.yarnrc.yml web/.YARNRC bunfig.toml .pypirc pip.conf pip.ini uv.toml poetry.toml .condarc
            app/.cargo/config .cargo/config.toml .mvn/settings.xml .m2/settings.xml .bundle/config
            tools/NuGet.Config .docker/config.json vcpkg-configuration.json .terraformrc
        `},
		{"Build and release automation", `
            .github/workflows/ci.yml .GITHUB/WORKFLOWS/ship.yaml sub/.github/workflows/helper.sh
            .github/actions/prepare/run.ts actions/compile/action.yaml action.yml .github/dependabot.yml
            .gitea/workflows/build.yml .forgejo/workflows/ci.yaml .gitlab-ci.yml .gitlab/ci/test.yml
            .circleci/config.yml .buildkite/pipeline.yml bitbucket-pipelines.yml .travis.yml
            Jenkinsfile Jenkinsfile.release azure-pipelines-prod.yml buildspec.yml cloudbuild.yaml
            renovate.json5 .pre-commit-config.yaml .husky/pre-commit .goreleaser.yml
            docker/Dockerfile api/Dockerfile.test ui/release.Dockerfile Containerfile Containerfile-prod
            .dockerignore Dockerfile.dev.dockerignore docker-compose.yml compose.override.yaml
            docker-bake.hcl .devcontainer/postCreate.sh .devcontainer.json docker/entrypoint.sh
            Makefile build/Makefile.release rules.mk Justfile Taskfile.dist.yml CMakeLists.txt
            build.rs build.bazel project/macros.bzl gradlew.bat gradle/wrapper/gradle-wrapper.jar
            .mvn/wrapper/maven-wrapper.properties mvnw.cmd Directory.Build.targets
            src/deploy.sh scripts/publish-prod.sh ci/test.py deploy/staging/hooks.sh helm/values.yaml
            infra/release.json linux/main.tf terraform/service.tf.json app/k8s/worker.yml
        `},
		{"Vendored code and submodules", `
            .gitmodules repo/.gitmodules projects/vendor/lib/readme.txt frontend/node_modules/p/index.js
            server/third_party/subtree/fixture.go Third-Party/Library/File.cs submodules/tool
            app/thirdparty/code.c .yarn/cache/module.zip .yarn/patches/update.patch ios/Pods/shared.m
        `},
	}
	for _, group := range groups {
		for _, name := range strings.Fields(group.paths) {
			got := SupplyChainWithGitlinks([]string{name}, nil)
			if len(got) != 1 || got[0].Name != group.name || got[0].Path != name || !IsBuildInput(name) || got[0].Reason == "" || strings.Contains(got[0].Reason, "required") {
				t.Errorf("%q got %+v, want category %s", name, got, group.name)
			}
		}
	}
}

func TestSupplyChainOrdinaryPaths(t *testing.T) {
	names := []string{
		"docs/dependency-locks.md", "src/go.module", "src/Package.json.go", "go.sum.bak",
		"ui/readme.md", "test/npm-shrinkwrap.json.fixture", "script/requirements.md",
		"service/requirementsNotes.txt", "requirements/README.md", "internal/queue/queue.go",
		"src/containerfileParser.py", "Dockerfile.md", "docs/jenkinsfile.rst", "docker-compose.yaml.example",
		"a/vendor_notes/example.txt", "tool/third_partyish/library.c", "src/Vendor.go",
		"user/settings.xml", "app/config.json", "configs/.cargo.toml", "var/editor.lock", "docs/README",
		".github/ISSUE_TEMPLATE/help.yml", ".github/workflow/sample.toml", ".github/pull_request_template.md",
		"tools/ci_notes/task.yaml", "infra/diagram.svg", "scripts/explain.js", "hooks/ci.go", "docs/模型/模型.md",
	}
	for _, paths := range [][]string{nil, {}, names} {
		if got := SupplyChainWithGitlinks(paths, nil); got == nil || len(got) != 0 {
			t.Errorf("expected non-nil empty result, got %+v", got)
		}
	}
}

func TestGitlinkPolicyMergesCustomAndConventionalPaths(t *testing.T) {
	custom := []string{"engine/runtime", "assets/other"}
	if got := SupplyChainWithGitlinks(custom, nil); len(got) != 0 {
		t.Fatal("ordinary paths alone were treated as submodules")
	}
	paths := append(slices.Clone(custom), "vendor/one", "pkg/package.json", "modules/.gitmodules")
	want := SupplyChainWithGitlinks(paths, custom)
	if len(want) != 2 || want[0].Path != "pkg/package.json" || want[1].Name != "Vendored code and submodules" ||
		want[1].Path != "assets/other" || !strings.Contains(want[1].Reason, "cannot read its external files") {
		t.Fatalf("wrong check or duplicate category: %+v", want)
	}
	slices.Reverse(paths)
	slices.Reverse(custom)
	if !slices.Equal(want, SupplyChainWithGitlinks(paths, custom)) {
		t.Fatal("check changed with input order")
	}
	bad := []string{"unsafe\npath"}
	if got := SupplyChainWithGitlinks(bad, bad); len(got) != 2 || got[0].Path != "" || got[1].Path != "" ||
		got[0].Name != "Invalid changed path" || got[1].Name != "Vendored code and submodules" {
		t.Fatalf("lost check or exposed invalid path: %+v", got)
	}
}

func TestSupplyChainAggregation(t *testing.T) {
	changed := []string{
		"z/go.sum", "clients/dependabot/package.json", "a/.github/actions/check/package.json",
		"lib/vendor/acme/.npmrc", "z/.cargo/config.toml", "z/deploy.sh", "z/.gitmodules",
		"../x", "a//b", "a/.github/actions/check/package.json",
	}
	want := []struct{ name, path string }{
		{"Invalid changed path", ""},
		{"Dependency manifests and locks", "a/.github/actions/check/package.json"},
		{"Package registry configuration", "lib/vendor/acme/.npmrc"},
		{"Build and release automation", "a/.github/actions/check/package.json"},
		{"Vendored code and submodules", "lib/vendor/acme/.npmrc"},
	}
	before := slices.Clone(changed)
	got := SupplyChainWithGitlinks(changed, nil)
	if !slices.Equal(changed, before) {
		t.Fatal("mutated caller's slice")
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %d categories", got, len(want))
	}
	for i, w := range want {
		if f := got[i]; f.Name != w.name || f.Path != w.path || f.Reason == "" || strings.Contains(f.Reason, "required") {
			t.Errorf("category %d got %+v, want %+v", i, f, w)
		}
	}
	slices.Reverse(changed)
	if reversed := SupplyChainWithGitlinks(changed, nil); !slices.Equal(got, reversed) {
		t.Fatal("output depends on path order")
	}
	got[0].Name = "new value"
	got[1].Path = "adjusted"
	if fresh := SupplyChainWithGitlinks(changed, nil); fresh[0].Name != want[0].name || fresh[1].Path != want[1].path {
		t.Fatal("results share mutable state")
	}
}

func TestSupplyChainMovesAndCompanionFiles(t *testing.T) {
	for _, paths := range [][]string{
		{"app/go.mod"},
		{"app/go.mod", "app/go.sum", "app/changelog.md"},
		{"app/project.txt", "app/go.mod"},
		{"app/requirements.txt", "app/go.mod", "app/go.sum", "app/reviewer_test.go"},
	} {
		got := SupplyChainWithGitlinks(paths, nil)
		if len(got) != 1 || got[0].Path != "app/go.mod" {
			t.Errorf("%v: lost category %+v", paths, got)
		}
	}
}

func TestSupplyChainInvalidPathsAreNotEchoed(t *testing.T) {
	for _, name := range []string{"", ".", "..", "/package.json", "pkg//a", "./a", "service/../go.sum",
		"D:/tools/Cargo.toml", "C:file.txt", `dir\go.mod`, "name/", "not\x00allowed", "bad\xff",
		"p\nq", "p\tq", "a\u202eb", "a\u200bb", "a\u2028b", "a\u2029b", " a/ok", "a/ b", "a /b",
		strings.Repeat("x", 4097)} {
		got := SupplyChainWithGitlinks([]string{name}, nil)
		if len(got) != 1 || got[0].Path != "" || got[0].Name != "Invalid changed path" || got[0].Reason == "" {
			t.Errorf("unexpected response for invalid path of %d bytes: %+v", len(name), got)
		}
	}
}

func TestSupplyChainDisplay(t *testing.T) {
	for _, file := range []string{
		"client tools/工程/package.json",
		strings.Repeat("a", 4096-len("/package.json")) + "/package.json",
		"src/" + strings.Repeat("模組😀/", 300) + "package.json",
	} {
		got := SupplyChainWithGitlinks([]string{file}, nil)
		if len(got) != 1 {
			t.Fatal("expected a dependency check")
		}
		name := got[0].Path
		if len(name) > 512 || !utf8.ValidString(name) || !strings.HasSuffix(name, "/package.json") ||
			!strings.HasPrefix(name, file[:3]) || strings.IndexFunc(name, control) >= 0 {
			t.Fatalf("unsafe or unhelpful display path %q", name)
		}
		if len(file) <= 512 && name != file || len(file) > 512 && !strings.Contains(name, "…") {
			t.Fatalf("unexpected clipping %q", name)
		}
	}
}

func BenchmarkSupplyChain(b *testing.B) {
	for _, tc := range []struct {
		label    string
		n        int
		pattern  string
		failures int
	}{
		{"ordinary", 256, "service/%d/internal/project/model.go", 0},
		{"vendored", 4096, "client/vendor/package%d/index.js", 1},
		{"nested", 256, strings.Repeat("a/", 2000) + "module%d/go.mod", 1},
	} {
		b.Run(tc.label, func(b *testing.B) {
			paths := make([]string, tc.n)
			var size int64
			for i := range paths {
				paths[i] = fmt.Sprintf(tc.pattern, i)
				size += int64(len(paths[i]))
			}
			b.SetBytes(size)
			b.ReportAllocs()
			for b.Loop() {
				if len(SupplyChainWithGitlinks(paths, nil)) != tc.failures {
					b.Fatal("unexpected classification")
				}
			}
		})
	}
}
