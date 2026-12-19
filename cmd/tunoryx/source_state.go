package main

import (
	"encoding/json"
	"errors"
	"os"
	"tunoryx/internal/gateway"
)

type savedSource struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}
type sourceState struct {
	Version  int                       `json:"version"`
	Sources  []savedSource             `json:"sources"`
	Metadata map[string]sourceMetadata `json:"metadata"`
	Managed  map[string]bool           `json:"managed"`
}

func (m *sources) statePath() string { return m.file + ".state" }
func (m *sources) loadState(seeds []string) (bool, error) {
	b, e := os.ReadFile(m.statePath())
	if os.IsNotExist(e) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	var v sourceState
	if e = json.Unmarshal(b, &v); e != nil {
		return false, e
	}
	if v.Version != 1 {
		return false, errors.New("unsupported subscription state")
	}
	for _, link := range seeds {
		if !validLink(link) {
			return false, errors.New("invalid subscription URL")
		}
		if m.add(link) {
			m.items[len(m.items)-1].Configured = true
		}
	}
	used := map[string]bool{}
	for _, i := range m.items {
		used[i.ID] = true
	}
	for _, s := range v.Sources {
		if !validLink(s.URL) || !validID(s.ID) {
			return false, errors.New("invalid saved subscription")
		}
		if used[s.ID] {
			return false, errors.New("duplicate subscription ID")
		}
		if !m.addWithID(s.URL, s.ID) {
			return false, errors.New("duplicate saved subscription URL")
		}
		used[s.ID] = true
	}
	if v.Managed != nil {
		m.managed = v.Managed
	}
	for _, i := range m.items {
		m.applyMetadata(i, v.Metadata[i.ID])
	}
	m.syncAvailabilityLocked()
	return true, nil
}
func (m *sources) applyMetadata(i *source, v sourceMetadata) {
	i.Name = v.Name
	i.ids = v.IDs
	i.membership = map[string]bool{}
	for _, id := range i.ids {
		i.membership[id] = true
	}
	i.Added = v.Added
	i.Unsupported = v.Unsupported
	i.Duplicates = v.Duplicates
	i.Import = v.Import
	i.LastRefresh = v.LastRefresh
	i.Disabled = v.Disabled
	if i.Disabled {
		i.State = "disabled"
		i.queued = false
	}
}
func (m *sources) saveMetadataLocked() error {
	v := sourceState{Version: 1, Sources: []savedSource{}, Metadata: map[string]sourceMetadata{}, Managed: m.managed}
	for _, i := range m.items {
		if !i.Configured {
			v.Sources = append(v.Sources, savedSource{i.ID, i.link})
		}
		v.Metadata[i.ID] = sourceMetadata{Name: i.Name, IDs: i.ids, Added: i.Added, Unsupported: i.Unsupported, Duplicates: i.Duplicates, Import: i.Import, LastRefresh: i.LastRefresh, Disabled: i.Disabled}
	}
	if e := writePrivateJSON(m.statePath(), v); e != nil {
		return e
	}
	m.syncAvailabilityLocked()
	return nil
}
func (m *sources) syncAvailabilityLocked() {
	if m.pool == nil {
		return
	}
	disabled := map[string]bool{}
	subscribed := map[string]bool{}
	for id := range m.managed {
		disabled[id] = true
	}
	for _, s := range m.items {
		if !s.Disabled {
			for _, id := range s.ids {
				delete(disabled, id)
				subscribed[id] = true
			}
		}
	}
	m.pool.SetSubscriptionAvailability(disabled, subscribed)
}
func (m *sources) importManual(text string) (gateway.ImportReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := map[string]bool{}
	report, e := m.pool.ImportDetailed(text, ids, 0, nil)
	if e != nil {
		return report, e
	}
	changed := map[string]bool{}
	for id := range ids {
		if m.managed[id] {
			changed[id] = true
			delete(m.managed, id)
		}
	}
	if len(changed) > 0 {
		if e = m.saveMetadataLocked(); e != nil {
			for id := range changed {
				m.managed[id] = true
			}
			return report, e
		}
	}
	return report, nil
}
