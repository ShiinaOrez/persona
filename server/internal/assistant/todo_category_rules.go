package assistant

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	categoryNameLimit  = 48
	categoryHintLimit  = 240
	categoryValueLimit = 200
)

type compiledTodoCategoryRule struct {
	categoryID assistantwire.TodoCategoryID
	rule       assistantwire.TodoCategoryRule
	pattern    *regexp.Regexp
}

type todoCategorySettings struct {
	wire  assistantwire.TodoCategorySettings
	rules []compiledTodoCategoryRule
}

type todoCategorySignals struct {
	title, project, source string
	repositories           []string
	fromInbox              bool
}

func (s todoCategorySignals) equal(other todoCategorySignals) bool {
	return s.title == other.title && s.project == other.project && s.source == other.source &&
		s.fromInbox == other.fromInbox && slices.Equal(s.repositories, other.repositories)
}

func categoryTextValid(value string, limit int) bool {
	return utf8.RuneCountInString(value) <= limit && !strings.ContainsFunc(value, unicode.IsControl)
}

func normalizeTodoCategoryRule(rule assistantwire.TodoCategoryRule) (compiledTodoCategoryRule, error) {
	rule.Value = strings.TrimSpace(rule.Value)
	out := compiledTodoCategoryRule{rule: rule}
	if rule.Value == "" || !categoryTextValid(rule.Value, categoryValueLimit) {
		return out, errors.New("rule value is empty or too long")
	}
	switch rule.Kind {
	case assistantwire.TodoCategoryRepository:
		identity, err := repository.ParseReference(rule.Value)
		if err != nil {
			return out, errors.New("enter a repository URL")
		}
		out.rule.Value = identity.CanonicalURL
	case assistantwire.TodoCategoryProject, assistantwire.TodoCategoryKeyword:
		out.rule.Value = strings.ToLower(rule.Value)
	case assistantwire.TodoCategoryOrigin:
		switch rule.Value {
		case "manual", "chat", "inbox", "github":
		default:
			return out, errors.New("unknown to-do source")
		}
	case assistantwire.TodoCategoryPattern:
		pattern, err := regexp.Compile("(?i)" + rule.Value)
		if err != nil {
			return out, errors.New("invalid title pattern")
		}
		out.pattern = pattern
	default:
		return out, errors.New("unknown rule type")
	}
	return out, nil
}

// Category order breaks ties within a rule kind. A linked repository or project is a stronger signal than a broad
// source or title match. A to-do can take only the first match.
func todoCategoryRuleRank(kind assistantwire.TodoCategoryRuleKind) int {
	switch kind {
	case assistantwire.TodoCategoryRepository:
		return 0
	case assistantwire.TodoCategoryProject:
		return 1
	case assistantwire.TodoCategoryOrigin:
		return 2
	default:
		return 3
	}
}

func compileTodoCategorySettings(in assistantwire.TodoCategorySettings) (todoCategorySettings, error) {
	if len(in.Categories) > assistantwire.MaxTodoCategories {
		return todoCategorySettings{}, errors.New("at most eight categories are allowed")
	}
	out := todoCategorySettings{wire: in}
	out.wire.Categories = make([]assistantwire.TodoCategory, 0, len(in.Categories))
	names := make(map[string]bool, len(in.Categories))
	ids := make(map[assistantwire.TodoCategoryID]bool, len(in.Categories))
	for _, category := range in.Categories {
		category.Name = strings.TrimSpace(category.Name)
		category.Hint = strings.TrimSpace(category.Hint)
		name := strings.ToLower(category.Name)
		if name == "" || names[name] || !categoryTextValid(category.Name, categoryNameLimit) {
			return todoCategorySettings{}, errors.New("category names must be short, nonempty and unique")
		}
		if category.ID == "" || ids[category.ID] || !categoryTextValid(category.Hint, categoryHintLimit) {
			return todoCategorySettings{}, errors.New("invalid category ID or hint")
		}
		if len(category.Rules) > assistantwire.MaxRulesPerTodoCategory {
			return todoCategorySettings{}, errors.New("at most twelve rules per category are allowed")
		}
		ids[category.ID], names[name] = true, true
		rules := category.Rules
		category.Rules = nil
		for _, rule := range rules {
			compiled, err := normalizeTodoCategoryRule(rule)
			if err != nil {
				return todoCategorySettings{}, err
			}
			if slices.Contains(category.Rules, compiled.rule) {
				continue
			}
			category.Rules = append(category.Rules, compiled.rule)
			if !category.Paused {
				compiled.categoryID = category.ID
				out.rules = append(out.rules, compiled)
			}
		}
		out.wire.Categories = append(out.wire.Categories, category)
	}
	slices.SortStableFunc(out.rules, func(a, b compiledTodoCategoryRule) int {
		return todoCategoryRuleRank(a.rule.Kind) - todoCategoryRuleRank(b.rule.Kind)
	})
	return out, nil
}

func (c todoCategorySettings) category(id assistantwire.TodoCategoryID) (assistantwire.TodoCategory, bool) {
	for _, category := range c.wire.Categories {
		if category.ID == id {
			return category, true
		}
	}
	return assistantwire.TodoCategory{}, false
}

func (c todoCategorySettings) ruleMatch(s todoCategorySignals) assistantwire.TodoCategoryID {
	for _, rule := range c.rules {
		if rule.matches(s) {
			return rule.categoryID
		}
	}
	return ""
}

func (r compiledTodoCategoryRule) matches(s todoCategorySignals) bool {
	switch r.rule.Kind {
	case assistantwire.TodoCategoryRepository:
		return slices.Contains(s.repositories, r.rule.Value)
	case assistantwire.TodoCategoryProject:
		return strings.EqualFold(s.project, r.rule.Value)
	case assistantwire.TodoCategoryOrigin:
		return s.source == r.rule.Value || r.rule.Value == "inbox" && s.fromInbox
	case assistantwire.TodoCategoryKeyword:
		return strings.Contains(strings.ToLower(s.title), r.rule.Value)
	case assistantwire.TodoCategoryPattern:
		return r.pattern.MatchString(s.title)
	}
	return false
}

func (s todoCategorySignals) suggestedRule() *assistantwire.TodoCategoryRule {
	if len(s.repositories) == 1 && categoryTextValid(s.repositories[0], categoryValueLimit) {
		return &assistantwire.TodoCategoryRule{Kind: assistantwire.TodoCategoryRepository, Value: s.repositories[0]}
	}
	if s.project != "" && categoryTextValid(s.project, categoryValueLimit) {
		return &assistantwire.TodoCategoryRule{Kind: assistantwire.TodoCategoryProject, Value: strings.ToLower(s.project)}
	}
	phrase := strings.TrimSpace(s.title)
	if phrase == "" || !categoryTextValid(phrase, categoryValueLimit) {
		return nil
	}
	return &assistantwire.TodoCategoryRule{Kind: assistantwire.TodoCategoryKeyword, Value: strings.ToLower(phrase)}
}
