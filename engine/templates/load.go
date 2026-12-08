package templates

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/loading"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
)

func (t *Templates) componentKey(key string) bool {
	schema := t.dependencies.WorldController.Schema()
	i, ok := schema.Index(key)
	return slices.Contains(reservedKeys, key) || ok && !schema.Info(int(i)).Core && !schema.Info(int(i)).Relation
}

func (t *Templates) checkKey(f *content.File, k toml.Key) error {
	if !t.componentKey(k[2]) {
		return f.ErrorAt(k, "template %q: unknown component %q", k[1], k[2])
	}
	return nil
}

// check rejects a template with more own resources than an entity can have.
func (t *Templates) check(f *content.File, k toml.Key, def any) error {
	own, over := 0, -1
	resourceOf := t.dependencies.World.ResourceOf.Index() + 1
	for i, ch := range def.(*TemplateDefinition).children {
		if ch.relation == resourceOf {
			if own++; own == 65 {
				over = i
			}
		}
	}
	if own > 64 {
		return childError(f, k, over, "template %q: %d children relate with resource_of, but an entity has at most 64 own resources", k[1], own)
	}
	return nil
}

func (t *Templates) decode(l *content.Loader, f *content.File, p toml.Primitive, name string, id uint32) error {
	md := &f.Metadata
	w := t.dependencies.WorldController
	schema := w.Schema()
	var raw map[string]toml.Primitive
	if err := md.PrimitiveDecode(p, &raw); err != nil {
		return err
	}
	for key := range raw {
		if !t.componentKey(key) {
			return fmt.Errorf("unknown component %q", key)
		}
	}
	def := &TemplateDefinition{}
	for ti := range schema.Len() {
		info := schema.Info(ti)
		v, ok := raw[info.Name]
		if !ok || info.Core || info.Relation {
			continue
		}
		val, err := w.DecodeValue(uint16(ti), md, v)
		if err != nil {
			return err
		}
		def.components = append(def.components, templateValue{table: uint16(ti), value: val})
	}
	if v, ok := raw["policy"]; ok {
		var policy string
		if err := md.PrimitiveDecode(v, &policy); err != nil {
			return err
		}
		res, err := loading.Resolve(loading.NamespacePolicy, nil, policy)
		if err != nil {
			return err
		}
		def.policy = uint16(res.ID)
	}
	if v, ok := raw["place"]; ok {
		place := true
		if err := md.PrimitiveDecode(v, &place); err != nil {
			return err
		}
		def.unplaced = !place
	}
	if v, ok := raw["every_tick"]; ok {
		if err := md.PrimitiveDecode(v, &def.everyTick); err != nil {
			return err
		}
	}
	if v, ok := raw["scope"]; ok {
		var mode string
		if err := md.PrimitiveDecode(v, &mode); err != nil {
			return err
		}
		m := slices.Index(schema.ModeNames(), mode)
		if m < 0 {
			return fmt.Errorf("unknown mode %q", mode)
		}
		def.scope, def.scoped = core.ModeID(m), true
	}
	if v, ok := raw["child"]; ok {
		var children []struct {
			Template core.Reference[TemplateDefinition] `toml:"template"`
			Relate   string                             `toml:"relate"`
		}
		if err := md.PrimitiveDecode(v, &children); err != nil {
			return err
		}
		for _, ch := range children {
			c := templateChild{template: ch.Template}
			if ch.Relate != "" {
				rel, ok := schema.Index(ch.Relate)
				if !ok || !schema.Info(int(rel)).Relation {
					return fmt.Errorf("unknown relation %q", ch.Relate)
				}
				c.relation = rel + 1
			}
			def.children = append(def.children, c)
		}
	}
	if v, ok := raw["trigger"]; ok {
		if err := t.decodeTriggers(l, f, v, name, def); err != nil {
			return err
		}
	}
	l.Set(t.Kind, id, def)
	return nil
}

// decodeTriggers declares a template's inline triggers as definitions of their own, so templates can share one by name.
func (t *Templates) decodeTriggers(l *content.Loader, f *content.File, v toml.Primitive, name string, def *TemplateDefinition) error {
	md := &f.Metadata
	kind := t.dependencies.Actions.TriggerKind
	var triggers []struct {
		Name string `toml:"name"`
		actions.TriggerDefinition
	}
	if err := md.PrimitiveDecode(v, &triggers); err != nil {
		return err
	}
	var contents []map[string]any
	if err := md.PrimitiveDecode(v, &contents); err != nil {
		return err
	}
	for i := range triggers {
		if triggers[i].Name == "" {
			return triggerError(f, name, i, "trigger %d has no name", i)
		}
		if triggers[i].On.ID() == 0 {
			return fmt.Errorf("trigger %d has no on = event", i)
		}
		if prev, ok := l.Inline(triggers[i].Name); ok {
			if !reflect.DeepEqual(prev, contents[i]) {
				return triggerError(f, name, i, "inline trigger %q is already defined with different contents", triggers[i].Name)
			}
			tid, _ := l.ID(kind, triggers[i].Name)
			ref := core.MakeReference[actions.TriggerDefinition](privilege.Token{}, kind, tid)
			if slices.Contains(def.triggers, ref) {
				return triggerError(f, name, i, "inline trigger %q is listed twice in this template", triggers[i].Name)
			}
			def.triggers = append(def.triggers, ref)
			continue
		}
		tid, fresh := l.Declare(kind, triggers[i].Name)
		if !fresh {
			return triggerError(f, name, i, "trigger %q is defined twice", triggers[i].Name)
		}
		l.SetInline(triggers[i].Name, contents[i])
		l.Set(kind, tid, &triggers[i].TriggerDefinition)
		def.triggers = append(def.triggers, core.MakeReference[actions.TriggerDefinition](privilege.Token{}, kind, tid))
	}
	return nil
}

// childError reports an error at the line of template k's i-th [[template.<name>.child]] table, or as File.ErrorAt does.
func childError(f *content.File, k toml.Key, i int, format string, args ...any) error {
	child := regexp.MustCompile(`^\s*\[\[\s*template\.` + regexp.QuoteMeta(k[1]) + `\.child\s*\]\]`)
	for n, line := range strings.Split(f.Text, "\n") {
		if child.MatchString(line) {
			if i == 0 {
				return fmt.Errorf("%s:%d: %s", f.Path, n+1, fmt.Sprintf(format, args...))
			}
			i--
		}
	}
	return f.ErrorAt(k, format, args...)
}

// triggerError reports an error at the line of template name's i-th [[template.<name>.trigger]] table, or of the template, without the path.
func triggerError(f *content.File, name string, i int, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	quoted := regexp.QuoteMeta(name)
	trigger := regexp.MustCompile(`^\s*\[\[\s*template\.` + quoted + `\.trigger\s*\]\]`)
	template := regexp.MustCompile(`^\s*\[\s*template\.` + quoted + `\s*\]`)
	at := 0
	for n, line := range strings.Split(f.Text, "\n") {
		if at == 0 && template.MatchString(line) {
			at = n + 1
		}
		if trigger.MatchString(line) {
			if i == 0 {
				return fmt.Errorf("line %d: %s", n+1, msg)
			}
			i--
		}
	}
	if at == 0 {
		return errors.New(msg)
	}
	return fmt.Errorf("line %d: %s", at, msg)
}
