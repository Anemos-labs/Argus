package codemap

import (
	"slices"
	"strings"
	"testing"
)

func TestCSProjectXML(t *testing.T) {
	const ref = `<ProjectReference Include="..\Shared\Shared.csproj"/>`
	wrap := func(s string) string { return "<Project><ItemGroup>" + s + "</ItemGroup></Project>" }
	valid := "\ufeff" + `<?xml version="1.0" encoding="utf-8"?>
	<Project xmlns="http://schemas.microsoft.com/developer/msbuild/2003">
	  <!-- <ProjectReference Include="Comment.csproj"/> -->
	  <PropertyGroup><TargetFramework>net8.0</TargetFramework></PropertyGroup>
	  <ItemGroup>
	    <PackageReference Include="Unused" Version="1.0"/>
	    <ProjectReference Include="..\Shared\Shared.csproj"><Project>{123}</Project><Name>Shared</Name></ProjectReference>
	    <ProjectReference Include='../Shared/./Shared.csproj'/>
	    <ProjectReference Include='../A &amp; B/Extra.CSPROJ'/>
	  </ItemGroup>
	</Project>`
	f := parseFile("Example.CSPROJ", "", []byte(valid))
	if f.Partial || f.CustomItems || !slices.Equal(f.Imports, []reference{{"../Shared/Shared.csproj", ""}, {"../A & B/Extra.CSPROJ", ""}}) {
		t.Fatalf("valid XML %+v", f)
	}
	for _, input := range []string{
		"<Project Condition='flag'><ItemGroup>" + ref + "</ItemGroup></Project>",
		"<Project><ItemGroup Condition='flag'>" + ref + "</ItemGroup></Project>",
		"<Project><Target Name='build'><ItemGroup>" + ref + "</ItemGroup></Target></Project>",
		"<Project><Choose><When Condition='value'><ItemGroup>" + ref + "</ItemGroup></When></Choose></Project>",
		wrap(`<ProjectReference Include='A.csproj' Condition='flag'/>`),
		wrap(`<ProjectReference Include='A.csproj' Include='B.csproj'/>`),
		wrap(`<ProjectReference Include='A.csproj'><ReferenceOutputAssembly>false</ReferenceOutputAssembly></ProjectReference>`),
		wrap(ref + `<ProjectReference Remove='../Shared/Shared.csproj'/>`),
		wrap(ref + `<ProjectReference Update='A.csproj'/>`),
		wrap(`<x:ProjectReference xmlns:x='urn:other' Include='A.csproj'/>`),
		wrap(`<ProjectReference Include=''/>`),
		wrap(ref) + "<Project/>",
		wrap(ref) + "bad",
		"<Project><ItemGroup>" + ref + "</Project>",
		"<Project/>" + wrap(ref),
		`<!DOCTYPE Project [<!ENTITY name "A.csproj">]>` + wrap(`<ProjectReference Include='&name;'/>`),
		`<?xml-stylesheet href="unknown"?>` + wrap(ref),
		"<Project>" + strings.Repeat("<x>", maxProjectDepth),
		"<Project>" + strings.Repeat("<x/>", maxProjectTokens/2) + "</Project>",
	} {
		got := parseFile("a.csproj", "", []byte(input))
		if !got.Partial || len(got.Imports) != 0 {
			t.Fatalf("unsupported XML %.150s produced %+v", input, got)
		}
	}
	for _, raw := range []string{
		"../Shared/*.csproj", "$(ProjectRoot)/Shared.csproj", "A.csproj;B.csproj",
		"%(ProjectName).csproj", "@(Projects)/A.csproj", "A%3BB.csproj", "../maybe?.csproj",
		"../A.vbproj", "file:///A.csproj", "/root/A.csproj", `C:\Area\A.csproj`,
		`\\server\folder\X.csproj`, `\root\A.csproj`, strings.Repeat("a", maxPathBytes) + ".csproj",
	} {
		got := parseFile("a.csproj", "", []byte(projectWith(raw)))
		if !got.Partial || len(got.Imports) != 0 {
			t.Fatalf("retained unsupported reference %q: %+v", raw, got)
		}
	}
}

func csGraph(t testing.TB, sources map[string]string) Report {
	t.Helper()
	files := map[string]*file{}
	partial := false
	for p, src := range sources {
		f := parseFile(p, "", []byte(src))
		files[p] = f
		partial = partial || f.Partial
	}
	g, err := resolve(t.Context(), files)
	if err != nil {
		t.Fatal(err)
	}
	return Report{Partial: partial || g.partial, Links: g.links}
}

func TestCSProjectPathAndTypeAmbiguity(t *testing.T) {
	for _, target := range []string{"../../Lib/Lib.csproj", "../lib/Lib.csproj", "../Lib/lib.csproj", "../missing.csproj", "./App.csproj"} {
		got := csGraph(t, map[string]string{
			"App/App.csproj": projectWith(target), "App/A.cs": "using Core; class A { Token token; }",
			"Lib/Lib.csproj": plainCSProject, "Lib/Token.cs": "namespace Core; public class Token {}",
		})
		if !got.Partial || len(got.Links) != 2 {
			t.Fatalf("invalid reference %q linked %+v", target, got)
		}
	}
	for name, files := range map[string]map[string]string{
		"same folder": {
			"P/A.csproj": plainCSProject, "P/B.csproj": plainCSProject,
			"P/Rate.cs": "class Rate {}", "P/Use.cs": "class Use { Rate value; }",
		},
		"folded collision": {
			"Lib/Lib.csproj": plainCSProject, "lib/LIB.CSPROJ": plainCSProject,
			"App/App.csproj": projectWith("../Lib/Lib.csproj"),
		},
		"nested custom source membership": {
			"P/Outer.csproj": plainCSProject, "P/A.cs": "class A {}",
			"P/sub/B.csproj": `<Project><ItemGroup><Compile Remove='B.cs'/></ItemGroup></Project>`,
			"P/sub/B.cs":     "class B { A borrowed; }",
		},
		"no project": {
			"A.cs": "class A {}", "B.cs": "class B { A ignored; }",
		},
		"two visible declarations": {
			"A/A.csproj": plainCSProject, "B/B.csproj": plainCSProject,
			"A/V.cs": "namespace Lib; public class Rate {}", "B/V.cs": "namespace Lib; public class Rate {}",
			"App/App.csproj": projectWith("../A/A.csproj", "../B/B.csproj"),
			"App/Use.cs":     "using Lib; class Use { Rate value; }",
		},
		"two namespace imports": {
			"App.csproj": plainCSProject, "A.cs": "namespace A; public class Rate {}", "B.cs": "namespace B; public class Rate {}",
			"Use.cs": "using A; using B; class Use { Rate value; }",
		},
		"split class": {
			"App.csproj": plainCSProject, "A.cs": "partial class Rate {}", "B.cs": "partial class Rate {}",
			"Use.cs": "class Use { Rate value; }",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := csGraph(t, files)
			if !got.Partial {
				t.Fatal("ambiguity not reported")
			}
			for _, link := range got.Links {
				if link.Kind != "module" || name == "folded collision" || name == "same folder" || link.From == "P/sub/B.cs" {
					t.Errorf("guessed link %+v", link)
				}
			}
		})
	}
}
