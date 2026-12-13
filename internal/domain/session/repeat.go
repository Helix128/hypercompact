package session

import (
	"strings"
	"unicode"

	"hypercompact/internal/domain/compact"
)

const repeatKind = compact.RepeatResultV1 + "/"

func repeatDecision(decisions map[string]Decision, normal Decision, recoverCmd string, policy compact.CostPolicy) Decision {
	// Only already committed calls can supply evidence.
	var ref string
	for _, d := range decisions {
		if d.ID != "" && d.Kind == normal.Kind && d.Hash == normal.Hash && d.Original == normal.Original &&
			(ref == "" || d.ID < ref) && VerifyDecision(d, recoverCmd) {
			ref = d.ID
		}
	}
	if ref == "" {
		return normal
	}
	if strings.ContainsFunc(normal.Original, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\t'
	}) {
		return normal
	}
	summary, ok := compact.PassingSummary(normal.Original)
	if !ok {
		return normal
	}
	view := "[hypercompact: identical to an earlier passing test result]\n" + summary + semanticFooter(recoverCmd, ref)
	if !projectionSaves(normal.Original, view) || !policy.PreferRepeat(normal.Kind, normal.View, view, normal.Original) {
		return normal
	}
	normal.View = view
	normal.Kind = repeatKind + ref + "/" + decisionDigest(normal)
	return normal
}
