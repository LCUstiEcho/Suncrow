package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/google/uuid"
)

type normalizedMentionMessage struct {
	ClientMessageID string
	Content         db.MessageContent
	AllowLegacyRefs bool
	Attachments     []chatAttachment
}

// normalizeMentionMessage applies the single entry boundary for legacy and v2
// message envelopes. Legacy tokens are parsed once here and converted by the
// submitter's transaction; bridge text calls the plain-text path and never reaches
// legacy token parsing.
func normalizeMentionMessage(contentVersion int, clientMessageID string, legacyText *string, parts []db.MessagePart, mentions []db.MentionSelection, attachments []chatAttachment, allowLegacy bool) (normalizedMentionMessage, error) {
	clientMessageID = strings.TrimSpace(clientMessageID)
	switch contentVersion {
	case db.MentionContentVersion:
		if legacyText != nil {
			return normalizedMentionMessage{}, &db.MentionInputError{Code: "invalid_content", MessageKey: "mention.error.mixed_content"}
		}
		if clientMessageID == "" {
			return normalizedMentionMessage{}, &db.MentionInputError{Code: "invalid_content", MessageKey: "mention.error.missing_client_message_id"}
		}
		content := db.MessageContent{
			ContentVersion: db.MentionContentVersion,
			Parts:          parts,
			Mentions:       mentions,
			Attachments:    attachmentRefs(attachments),
		}
		return normalizedMentionMessage{
			ClientMessageID: clientMessageID,
			Content:         content,
			Attachments:     attachments,
		}, nil
	case 0, 1:
		if legacyText == nil {
			return normalizedMentionMessage{}, &db.MentionInputError{Code: "invalid_content", MessageKey: "mention.error.invalid_content"}
		}
		if clientMessageID == "" {
			clientMessageID = uuid.NewString()
		}
		var content db.MessageContent
		if allowLegacy {
			content = db.ParseLegacyMessage(*legacyText)
		} else {
			content = db.PlainMessageContent(*legacyText, nil)
		}
		content.Attachments = attachmentRefs(attachments)
		return normalizedMentionMessage{
			ClientMessageID: clientMessageID,
			Content:         content,
			AllowLegacyRefs: allowLegacy,
			Attachments:     attachments,
		}, nil
	default:
		return normalizedMentionMessage{}, &db.MentionInputError{Code: "invalid_content", MessageKey: "mention.error.unsupported_content_version"}
	}
}

func attachmentRefs(atts []chatAttachment) []db.MessageAttachment {
	out := make([]db.MessageAttachment, 0, len(atts))
	for _, att := range atts {
		out = append(out, db.MessageAttachment{Name: att.Name, Path: att.Path, Size: att.Size})
	}
	return out
}

func plainTextFromParts(parts []db.MessagePart) string {
	var b strings.Builder
	for _, part := range parts {
		switch part.Type {
		case "text":
			b.WriteString(part.Text)
		case "mention":
			if part.LegacyUntracked && part.Label != "" {
				b.WriteString("@")
				b.WriteString(part.Label)
			} else {
				b.WriteString("@" + part.MentionID)
			}
		}
	}
	return b.String()
}

func validateLegacyMessageLength(text string, max int) error {
	if max > 0 && utf8.RuneCountInString(text) > max {
		return &db.MentionInputError{Code: "invalid_content", MessageKey: "mention.error.message_too_long"}
	}
	return nil
}

func summarizeMentionMessage(content db.MessageContent, attachments []chatAttachment) string {
	text := strings.TrimSpace(plainTextFromParts(content.Parts))
	if text == "" && len(attachments) > 0 {
		text = "Message with attachments"
	}
	if text == "" && len(content.Mentions) > 0 {
		text = "Message with referenced resources"
	}
	return firstLine(text, 200)
}

func (s *Server) requestActorID(r *http.Request) int64 {
	if s == nil || r == nil {
		return 0
	}
	if principal := s.requestPrincipal(r); principal != nil && principal.User != nil {
		return principal.User.ID
	}
	return 0
}

func mustMarshalParts(parts []db.MessagePart) json.RawMessage {
	raw, err := json.Marshal(parts)
	if err != nil {
		panic(err)
	}
	return raw
}

func visibleTextFromCommitted(parts []db.MessagePart, mentions []db.CommittedMention) string {
	labels := make(map[string]string, len(mentions))
	for _, mention := range mentions {
		label := strings.TrimSpace(mention.Display.Label)
		if label == "" {
			label = mention.MentionID
		}
		labels[mention.MentionID] = label
	}
	var b strings.Builder
	for _, part := range parts {
		switch part.Type {
		case "text":
			b.WriteString(part.Text)
		case "mention":
			label := labels[part.MentionID]
			if label == "" {
				label = part.Label
			}
			if label != "" {
				b.WriteString("@")
				b.WriteString(label)
			} else {
				b.WriteString("@")
				b.WriteString(part.MentionID)
			}
		}
	}
	return b.String()
}

type mentionMessageResponse struct {
	Status string `json:"status"`
	Mode   string `json:"mode,omitempty"`
	Reply  string `json:"reply,omitempty"`
	*db.CommittedMessage
}
