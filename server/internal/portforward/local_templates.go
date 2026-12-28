package portforward

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type localForwardOptions struct {
	ListenAllIPv4     bool    `json:"listen_all_ipv4"`
	LocalPortOverride *uint16 `json:"local_port_override"`
}

type localForwardState struct {
	Rules map[string]localForwardOptions `json:"rules"`
}

type localTemplates struct {
	path       string
	state      localForwardState
	templates  []Rule
	revision   int64
	controller *Controller
}

func openLocalTemplates(path string, c *Controller) (*localTemplates, error) {
	r := &localTemplates{path: path, controller: c, revision: -1}
	data, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(data, &r.state); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if r.state.Rules == nil {
		r.state.Rules = make(map[string]localForwardOptions)
	}
	return r, nil
}

func (r *localTemplates) save(state localForwardState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(r.path), 0700); err != nil {
		return err
	}
	if err = writeFile(r.path, data); err != nil {
		return err
	}
	r.state = state
	return nil
}

func (r *localTemplates) apply(revision int64, templates []Rule) error {
	if revision < 0 || len(templates) > 200 {
		return ErrInvalidRule
	}
	if revision < r.revision {
		return nil
	}
	state := r.state
	state.Rules = make(map[string]localForwardOptions)
	for _, template := range templates {
		if options, exists := r.state.Rules[template.ID]; exists {
			state.Rules[template.ID] = options
		}
	}
	if err := r.controller.ReconcileTemplates(revision, effectiveForwardRules(templates, state.Rules)); err != nil {
		return err
	}
	r.templates, r.revision = templates, revision
	// The controller has already retired deleted sockets if writing fails.
	return r.save(state)
}

func (r *localTemplates) configure(id string, options localForwardOptions) error {
	if r.revision < 0 || options.LocalPortOverride != nil && *options.LocalPortOverride == 0 {
		return ErrInvalidRule
	}
	found := false
	for _, rule := range r.templates {
		if rule.ID == id {
			found = true
			break
		}
	}
	if !found {
		return ErrInvalidRule
	}
	state := r.state
	state.Rules = make(map[string]localForwardOptions)
	for key, saved := range r.state.Rules {
		state.Rules[key] = saved
	}
	state.Rules[id] = options
	if err := r.save(state); err != nil {
		return err
	}
	return r.controller.ReconcileTemplates(r.revision, effectiveForwardRules(r.templates, state.Rules))
}

func effectiveForwardRules(templates []Rule, options map[string]localForwardOptions) []Rule {
	rules := make([]Rule, 0, len(templates))
	for _, rule := range templates {
		opt := options[rule.ID]
		if rule.TargetHost == "" {
			rule.TargetHost = "127.0.0.1"
		}
		rule.ListenAllIPv4 = opt.ListenAllIPv4
		if opt.LocalPortOverride != nil && *opt.LocalPortOverride != 0 {
			rule.LocalPort = *opt.LocalPortOverride
		}
		rules = append(rules, rule)
	}
	return rules
}

type localTemplateStatus struct {
	RuleStatus
	TemplateLocalPort uint16  `json:"template_local_port"`
	LocalPortOverride *uint16 `json:"local_port_override"`
	AppliedRevision   int64   `json:"applied_revision"`
}

func (r *localTemplates) status() []localTemplateStatus {
	bases := make(map[string]uint16, len(r.templates))
	for _, rule := range r.templates {
		bases[rule.ID] = rule.LocalPort
	}
	rules := r.controller.Status()
	result := make([]localTemplateStatus, 0, len(rules))
	for _, rule := range rules {
		result = append(result, localTemplateStatus{
			RuleStatus: rule, TemplateLocalPort: bases[rule.ID],
			LocalPortOverride: r.state.Rules[rule.ID].LocalPortOverride, AppliedRevision: r.revision,
		})
	}
	return result
}
