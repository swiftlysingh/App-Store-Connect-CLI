package shared

import (
	"flag"
	"strings"
	"sync"
)

var manifestDefaultExpressions sync.Map

// RegisterManifestDefaultExpression records a source-owned symbolic default
// for a flag whose concrete default changes at command construction time.
func RegisterManifestDefaultExpression(commandFlag *flag.Flag, expression string) {
	if commandFlag == nil || !validManifestDefaultExpression(expression) {
		return
	}
	manifestDefaultExpressions.Store(commandFlag, expression)
}

// ManifestDefaultExpressionFor returns the symbolic default registered for
// this exact flag instance.
func ManifestDefaultExpressionFor(commandFlag *flag.Flag) (string, bool) {
	if commandFlag == nil {
		return "", false
	}
	expression, ok := manifestDefaultExpressions.Load(commandFlag)
	if !ok {
		return "", false
	}
	value, ok := expression.(string)
	return value, ok && validManifestDefaultExpression(value)
}

func validManifestDefaultExpression(value string) bool {
	if value == "" || len(value) > 64 || value != strings.TrimSpace(value) {
		return false
	}
	for _, character := range value {
		if (character >= 'a' && character <= 'z') ||
			(character >= '0' && character <= '9') ||
			strings.ContainsRune("._", character) {
			continue
		}
		return false
	}
	return true
}
