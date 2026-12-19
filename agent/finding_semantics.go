package agent

import "github.com/LCUstiEcho/suncrow/db"

func findingAssessmentFor(n *db.Node, assessments map[int64]db.FindingAssessment) db.FindingAssessment {
	if n != nil {
		if assessment, ok := assessments[n.ID]; ok {
			return assessment
		}
	}
	status := ""
	if n != nil {
		status = findingPayloadStatus(n)
	}
	return db.FindingAssessment{
		Status:    status,
		Semantics: db.ClassifyFinding(status, false),
	}
}

func findingOpenForAction(n *db.Node, assessments map[int64]db.FindingAssessment) bool {
	return n != nil && n.Kind == db.KindFinding &&
		findingAssessmentFor(n, assessments).Semantics.OpenForAction
}
