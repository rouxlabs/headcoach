package server

import (
	"net/url"
	"slices"
	"strings"

	"github.com/rouxlabs/headcoach/internal/store"
)

// kindFields reads what drives a task from a request: its kind, one of store.Kinds or empty to
// clear it, and its ref, an http or https URL or empty. A refused value changes nothing.
func kindFields(data map[string]any, set store.Fields) error {
	if _, ok := data["kind"]; ok {
		kind := strings.ToLower(strings.TrimSpace(str(data, "kind")))
		if kind == "none" {
			kind = ""
		}
		if kind != "" && !slices.Contains(store.Kinds, kind) {
			return fail(400, "Unknown kind '%s'. Known: %s, or none", kind, strings.Join(store.Kinds, ", "))
		}
		set["kind"] = kind
	}
	if _, ok := data["ref"]; ok {
		ref := strings.TrimSpace(str(data, "ref"))
		if u, err := url.Parse(ref); ref != "" && (err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "") {
			return fail(400, "'%s' is not a link: a ref is an http or https URL", ref)
		}
		set["ref"] = ref
	}
	return nil
}

// shownKind is the kind the boards show for a task, see store.ShownKind.
func (s *Server) shownKind(task *store.Task) (string, error) {
	drives, err := s.st.HasChildren(task.ID)
	if err != nil {
		return "", err
	}
	return store.ShownKind(task, drives, slices.Contains(s.cfg.Tracked, task.Profile)), nil
}
