package staffview

// Copy is the English text for this interface. A translation replaces this
// file. Values are plain text and are inserted escaped. DecisionRecorded
// keeps a %s for the decision phrase.
type Copy struct {
	Lang                  string
	Title                 string
	Intro                 string
	None                  string
	OrderLabel            string
	AttemptLabel          string
	OutcomeLabel          string
	OutcomeUnknown        string
	EvidenceLabel         string
	NoEvidence            string
	DecisionLegend        string
	ConfirmedDelivered    string
	ConfirmedNotDelivered string
	DecisionRecorded      string
	BadForm               string
	DecisionRejected      string
	AttemptMissing        string
	NotUncertain          string
	DecisionNotRecorded   string
	ListUnreadable        string
	PageUnreadable        string
	MethodNotAllowed      string
}

// Text is the only user-facing copy for the staff view.
var Text = Copy{
	Lang:                  "en",
	Title:                 "Uncertain sends",
	Intro:                 "These sends have an unknown outcome. Recording a decision keeps that record on the attempt. The decision does not send the message.",
	None:                  "No uncertain attempts.",
	OrderLabel:            "Order reference",
	AttemptLabel:          "Attempt reference",
	OutcomeLabel:          "Outcome",
	OutcomeUnknown:        "unknown",
	EvidenceLabel:         "Last evidence",
	NoEvidence:            "No evidence was recorded.",
	DecisionLegend:        "Record a decision",
	ConfirmedDelivered:    "confirmed delivered",
	ConfirmedNotDelivered: "confirmed not delivered",
	DecisionRecorded:      "Decision recorded: %s.",
	BadForm:               "The decision form could not be read.",
	DecisionRejected:      "That decision is not one staff can record.",
	AttemptMissing:        "That attempt is not in the store.",
	NotUncertain:          "This attempt is no longer uncertain, so no decision was recorded.",
	DecisionNotRecorded:   "The decision could not be recorded.",
	ListUnreadable:        "The attempt list could not be read.",
	PageUnreadable:        "The page could not be shown.",
	MethodNotAllowed:      "Method not allowed.",
}
