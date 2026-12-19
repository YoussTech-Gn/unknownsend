package staffview

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"sort"

	"github.com/YoussTech-Gn/unknownsend/internal/dispatch"
)

//go:embed page.tmpl
var pageSource string

var page = template.Must(template.New("page").Parse(pageSource))

// Handler serves the staff page for one dispatch attempts file.
type Handler struct {
	store *dispatch.Store
	path  string
}

// New opens the dispatch store at path and serves it. The file is created
// when it does not exist, same as dispatch.Open.
func New(path string) (*Handler, error) {
	store, err := dispatch.Open(path)
	if err != nil {
		return nil, err
	}
	return &Handler{store: store, path: path}, nil
}

type pageData struct {
	Text     Copy
	Attempts []attemptView
	Notice   string
	Error    string
	ShowNone bool
}

type attemptView struct {
	Order     string
	Reference string
	Outcome   string
	Evidence  string
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.list(w, r)
	case http.MethodPost:
		h.decide(w, r)
	default:
		h.renderProblem(w, http.StatusMethodNotAllowed, Text.MethodNotAllowed)
	}
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	data := pageData{Text: Text}
	if notice, ok := recordedNotice(r.URL.Query().Get("recorded")); ok {
		data.Notice = notice
	}
	attempts, err := h.uncertain()
	if err != nil {
		data.Error = Text.ListUnreadable
		h.render(w, http.StatusInternalServerError, data)
		return
	}
	data.Attempts = attempts
	data.ShowNone = len(attempts) == 0
	h.render(w, http.StatusOK, data)
}

func (h *Handler) decide(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.renderProblem(w, http.StatusBadRequest, Text.BadForm)
		return
	}
	reference := r.PostFormValue("reference")
	decision := r.PostFormValue("decision")
	status, evidence, ok := decisionOf(decision)
	if !ok {
		h.renderProblem(w, http.StatusBadRequest, Text.DecisionRejected)
		return
	}
	if reference == "" {
		h.renderProblem(w, http.StatusBadRequest, Text.AttemptMissing)
		return
	}
	refs, err := h.references()
	if err != nil {
		h.renderProblem(w, http.StatusInternalServerError, Text.ListUnreadable)
		return
	}
	if !contains(refs, reference) {
		h.renderProblem(w, http.StatusNotFound, Text.AttemptMissing)
		return
	}
	attempt, err := h.store.Get(reference)
	if err != nil {
		h.renderProblem(w, http.StatusInternalServerError, Text.ListUnreadable)
		return
	}
	if attempt.Status != dispatch.Unknown {
		h.renderProblem(w, http.StatusConflict, Text.NotUncertain)
		return
	}
	if err := h.store.Transition(reference, status, evidence); err != nil {
		h.renderProblem(w, http.StatusConflict, Text.DecisionNotRecorded)
		return
	}
	target := r.URL.Path
	if target == "" {
		target = "/"
	}
	http.Redirect(w, r, target+"?recorded="+url.QueryEscape(decision), http.StatusSeeOther)
}

func (h *Handler) renderProblem(w http.ResponseWriter, status int, message string) {
	data := pageData{Text: Text, Error: message}
	attempts, err := h.uncertain()
	if err != nil {
		data.Error = Text.ListUnreadable
		h.render(w, http.StatusInternalServerError, data)
		return
	}
	data.Attempts = attempts
	data.ShowNone = len(attempts) == 0
	h.render(w, status, data)
}

func (h *Handler) render(w http.ResponseWriter, status int, data pageData) {
	var buf bytes.Buffer
	if err := page.Execute(&buf, data); err != nil {
		http.Error(w, Text.PageUnreadable, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// A stored copy would keep showing an attempt as uncertain after a decision.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if _, err := w.Write(buf.Bytes()); err != nil {
		return
	}
}

// uncertain loads unknown attempts. Ids come from the attempts file because
// Store has no exported list; the attempt shown is the one Store.Get returns.
func (h *Handler) uncertain() ([]attemptView, error) {
	refs, err := h.references()
	if err != nil {
		return nil, err
	}
	views := make([]attemptView, 0)
	for _, ref := range refs {
		attempt, err := h.store.Get(ref)
		if err != nil {
			return nil, err
		}
		if attempt.Status != dispatch.Unknown {
			continue
		}
		evidence := attempt.Evidence
		if evidence == "" {
			evidence = Text.NoEvidence
		}
		views = append(views, attemptView{
			Order:     attempt.Order,
			Reference: attempt.Reference,
			Outcome:   Text.OutcomeUnknown,
			Evidence:  evidence,
		})
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Order != views[j].Order {
			return views[i].Order < views[j].Order
		}
		return views[i].Reference < views[j].Reference
	})
	return views, nil
}

// references reads attempt ids from the file Store writes. The values are
// ignored; Store.Get loads each attempt under the store lock.
func (h *Handler) references() ([]string, error) {
	data, err := os.ReadFile(h.path)
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	refs := make([]string, 0, len(raw))
	for ref := range raw {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	return refs, nil
}

func decisionOf(decision string) (dispatch.Status, string, bool) {
	switch decision {
	case Text.ConfirmedDelivered:
		return dispatch.Delivered, Text.ConfirmedDelivered, true
	case Text.ConfirmedNotDelivered:
		// The stored statuses have no separate "not delivered". Failed is the
		// status that means the send did not arrive. The page shows the
		// decision phrase, not this status word, while the attempt is unknown.
		return dispatch.Failed, Text.ConfirmedNotDelivered, true
	default:
		return "", "", false
	}
}

func recordedNotice(decision string) (string, bool) {
	switch decision {
	case Text.ConfirmedDelivered, Text.ConfirmedNotDelivered:
		return fmt.Sprintf(Text.DecisionRecorded, decision), true
	default:
		return "", false
	}
}

func contains(refs []string, reference string) bool {
	for _, ref := range refs {
		if ref == reference {
			return true
		}
	}
	return false
}
