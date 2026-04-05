package reference

import _ "embed"

// ReferenceMarkdown is the embedded operational reference shipped with orxtr.
//
//go:embed reference.md
var ReferenceMarkdown string
