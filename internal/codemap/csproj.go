package codemap

import (
	"bytes"
	"encoding/xml"
	"io"
	"path"
	"strings"
	"unicode"
)

const (
	msbuildXML       = "http://schemas.microsoft.com/developer/msbuild/2003"
	maxProjectTokens = 16 << 10
	maxProjectDepth  = 32
)

// Keep a literal relative path, independent of the manifest's current
// directory. Moving an unchanged project must rebind its references.
func projectPath(raw string) string {
	p := strings.ReplaceAll(raw, "\\", "/")
	if len(p) > maxPathBytes || strings.TrimSpace(p) != p || path.IsAbs(p) ||
		strings.ContainsAny(p, ":;*?$%") || strings.Contains(p, "@(") ||
		strings.IndexFunc(p, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 ||
		!strings.EqualFold(path.Ext(p), ".csproj") {
		return ""
	}
	return path.Clean(p)
}

func projectElement(name xml.Name) bool {
	return name.Space == "" || name.Space == msbuildXML
}

// Read ordinary Project/ItemGroup/ProjectReference declarations only. This
// decoder has no custom entities, charset loader or access to a filesystem.
// Failed XML validation discards all facts, even those seen before the error.
func (f *file) parseCSProject(src []byte) {
	if !f.readCSProject(bytes.TrimPrefix(src, []byte("\xef\xbb\xbf"))) {
		f.Imports = nil
		f.Partial, f.CustomItems = true, true
	}
}

func (f *file) readCSProject(src []byte) bool {
	decoder := xml.NewDecoder(bytes.NewReader(src))
	depth := 0
	var root, group, modified bool
	var pending string
	for range maxProjectTokens {
		token, err := decoder.Token()
		if err == io.EOF {
			if modified {
				// Remove/Update can invalidate an earlier literal item.
				f.Imports = nil
			}
			return root && depth == 0
		}
		if err != nil {
			return false
		}
		switch t := token.(type) {
		case xml.Directive:
			return false
		case xml.ProcInst:
			if root || t.Target != "xml" {
				return false
			}
		case xml.StartElement:
			if depth >= maxProjectDepth || len(t.Attr) > 64 {
				return false
			}
			local := t.Name.Local
			if depth == 0 {
				if root || local != "Project" || !projectElement(t.Name) {
					return false
				}
				for _, a := range t.Attr {
					if strings.EqualFold(a.Name.Local, "Condition") {
						return false
					}
				}
				root = true
			}
			if depth == 1 {
				group = local == "ItemGroup" && projectElement(t.Name)
				for _, a := range t.Attr {
					if strings.EqualFold(a.Name.Local, "Condition") {
						group = false
					}
				}
			}
			if pending != "" && (depth != 3 || !projectElement(t.Name) || local != "Project" && local != "Name") {
				// Aliases and ReferenceOutputAssembly can change visibility.
				pending, f.Partial = "", true
			}
			switch local {
			case "ProjectReference":
				valid := group && depth == 2 && projectElement(t.Name)
				var include string
				for _, a := range t.Attr {
					switch {
					case a.Name.Space == "" && a.Name.Local == "Include" && include == "":
						include = projectPath(a.Value)
						valid = valid && include != ""
					case strings.EqualFold(a.Name.Local, "Remove"), strings.EqualFold(a.Name.Local, "Update"):
						modified, valid = true, false
					default:
						valid = false
					}
				}
				if valid && include != "" {
					pending = include
				} else {
					f.Partial = true
				}
			case "Compile", "EnableDefaultItems", "EnableDefaultCompileItems", "DefaultItemExcludes":
				// Do not infer source ownership for customized file lists.
				f.CustomItems, f.Partial = true, true
			case "Import", "ImportGroup":
				f.Partial = true
			}
			depth++
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(t)) != 0 {
				return false
			}
			if pending != "" && depth == 3 && len(bytes.TrimSpace(t)) > 0 {
				pending, f.Partial = "", true
			}
		case xml.EndElement:
			depth--
			if depth == 2 && pending != "" {
				f.addImport(pending, "")
				pending = ""
			}
		}
	}
	return false
}
