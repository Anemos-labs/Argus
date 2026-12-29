# C# project references in repository maps

Argus reads tracked `.csproj` and `.cs` blobs directly from the selected Git tree. It follows literal local project references and uses them to decide which type declarations a source file may see. The [map](codemap.md) works without a .NET SDK, solution file or restored packages. Scanning never runs MSBuild, reads an imported project from disk, invokes a generator or loads a referenced assembly.

## Reading a route

Suppose `Report/Report.csproj` contains this declaration.

```xml
<Project Sdk="Microsoft.NET.Sdk">
  <ItemGroup>
    <ProjectReference Include="..\Domain\Domain.csproj" />
  </ItemGroup>
</Project>
```

If `Domain/Rate.cs` declares a public type `Billing.Rate`, a file in Report that imports `Billing` and calls `Rate.Get()` can link directly to that source. An unrelated project declaring another `Billing.Rate` stays out of the result. A test in a third project can in turn call Report. Follow **Callers** from `Domain/Rate.cs` to see those files in increasing distance.

| From | To | Link | Evidence |
| --- | --- | --- | --- |
| `Report/Summary.cs` | `Report/Report.csproj` | `module` | Nearest unambiguous project |
| `Report/Report.csproj` | `Domain/Domain.csproj` | `module` | Literal project reference |
| `Report/Summary.cs` | `Domain/Rate.cs` | `imports` | Imported namespace, alias or static type |
| `Tests/Contract.cs` | `Report/Summary.cs` | `uses` | Qualified type reference |

The test list recognizes filenames ending in `Test.cs`, `Tests.cs` or `Specs.cs` and common attributes such as `[Fact]`, `[Theory]`, `[Test]`, `[TestCase]` and `[TestMethod]`. These are candidate source files. No test is executed by mapping.

## What the index can establish

- The project reader accepts the ordinary XML layout above and the legacy MSBuild XML namespace. It accepts either slash style and resolves a literal `Include` relative to the referencing manifest. The normalized path must stay inside the tree and match an indexed project exactly. Absolute, drive, network, wildcard, property, item-list and encoded paths are omitted. The reader rejects XML directives, and malformed XML discards all references already read from that file.
- An eligible source uses the nearest ancestor directory containing a single project. A case collision or multiple projects in the same directory block guessed ownership. Custom source lists, including `Compile` items, also block inferred ownership. The reader skips C# files and projects under `bin` and `obj`.
- A source can use types in its own project and public types in directly referenced projects. The index recognizes a single block or file-scoped namespace, top-level classes, records, structs, interfaces and enums, common typed declarations, aliases, static calls and qualified names. A namespace import alone does not connect every file in the namespace. Competing visible declarations and types split across multiple files are withheld.
- A PR can change a project reference while leaving its consumers untouched. The map rebinds those consumers in the temporary overlay and preserves evidence from both revisions. A trusted base update rebinds paths after moves or skipped pushes. Version 8 invalidates earlier cache records, including a previous empty map of a C# repository. Rebuild the baseline to restore search and tracing after the upgrade.

## When to check the build

The map reports partial coverage for unresolved project references, ambiguous ownership, unsupported conditions, custom item lists and parsing or resolution limits. A `ProjectReference` removal or update can affect earlier declarations, so the reader withholds that project's reference list. It skips simple string interpolation and stops at conditional compilation or complex interpolated strings. Check the source and project settings before relying on an absent link.

The index does not evaluate target frameworks, property expansion, SDK defaults, transitive assembly references, package assets, `Directory.Build.*`, source generators or global imports across files. Type recognition is lexical. Shadowing, lower-case type names, custom aliases, nested namespaces, overloads, generated members and runtime dispatch can produce omissions or extra candidates even when no coverage warning appears.

In addition to the [shared limits](codemap.md#coverage-and-limits), each project reader allows 16,384 XML tokens, 32 nesting levels and 64 attributes per element. Each source allows 65,536 lexical tokens. Type resolution skips a source with more than 64 imports or an owner with more than 64 direct projects. A graph has a budget of two million C# type lookup probes.

## Reproduce the checks

```sh
go test -race -count=2 ./internal/codemap ./tests/mapproof ./tests/benchproof
go test -run '^TestCS' -count=1 -v ./internal/codemap
go test -run '^$' -bench '^BenchmarkCSProjectMap$' -benchmem -count=5 -benchtime=1s ./internal/codemap
```

The benchmark builds 120 synthetic copies of a four-project layout, totaling 1,920 files. The copies reuse namespaces and type names. A one-file PR has six expected callers and two suggested tests. The fixture includes unrelated declarations, a project-local type, a caller without a direct project reference and names occurring only in comments or strings.

| Starting state | Median per analysis | Sample range |
| --- | ---: | ---: |
| Forced rebuild | 115.01 ms | 94.60–118.86 ms |
| Matching cache | 12.77 ms | 12.40–13.76 ms |

These are five one-second samples per mode on Linux amd64 with Go 1.26.10 and an AMD Ryzen 9 5900X. Each operation includes local Git reads and impact analysis. History construction, external transfers and model review are excluded. Timings vary with the machine and its filesystem cache. The tests assert map behavior without timing thresholds.
