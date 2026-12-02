package hookcodec

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/tailscale/hujson"
)

// handlerDocument edits selected JSON nodes after the Hook codec has qualified
// their shape. Unlike replacing an event array, this preserves peer literals.
type handlerDocument struct {
	original aggregate.Document
	root     hujson.Value
	hooks    map[string][]hookGroup
}

func openHandlerDocument(original aggregate.Document, inputs handlerInputs) (*handlerDocument, error) {
	hooks, err := inputs.read(original)
	if err != nil {
		return nil, err
	}
	content := original.Content()
	if !original.Exists() {
		content = []byte("{}\n")
	}
	root, err := hujson.Parse(content)
	if err != nil {
		return nil, err
	}
	return &handlerDocument{original: original, root: root, hooks: hooks}, nil
}

func hookMember(obj *hujson.Object, key string) *hujson.Value {
	for i := range obj.Members {
		if obj.Members[i].Name.Value.(hujson.Literal).String() == key {
			return &obj.Members[i].Value
		}
	}
	return nil
}

func addHookMember(obj *hujson.Object, key string, value hujson.ValueTrimmed) *hujson.Value {
	member := hujson.ObjectMember{Name: hujson.Value{Value: hujson.String(key)}, Value: hujson.Value{Value: value}}
	if len(obj.Members) > 0 {
		member.Name.BeforeExtra = slices.Clone(obj.Members[len(obj.Members)-1].Name.BeforeExtra)
		member.Value.BeforeExtra = slices.Clone(obj.Members[len(obj.Members)-1].Value.BeforeExtra)
	}
	obj.Members = append(obj.Members, member)
	return &obj.Members[len(obj.Members)-1].Value
}

func removeHookMember(obj *hujson.Object, key string) {
	obj.Members = slices.DeleteFunc(obj.Members, func(member hujson.ObjectMember) bool {
		return member.Name.Value.(hujson.Literal).String() == key
	})
}

func (doc *handlerDocument) rootObject() *hujson.Object { return doc.root.Value.(*hujson.Object) }

func (doc *handlerDocument) hooksObject(create bool) *hujson.Object {
	root := doc.rootObject()
	node := hookMember(root, "hooks")
	if node == nil && create {
		node = addHookMember(root, "hooks", &hujson.Object{})
		doc.hooks = make(map[string][]hookGroup)
	}
	if node == nil {
		return nil
	}
	return node.Value.(*hujson.Object)
}

func (doc *handlerDocument) eventArray(event string, create bool) *hujson.Array {
	hooks := doc.hooksObject(create)
	if hooks == nil {
		return nil
	}
	node := hookMember(hooks, event)
	if node == nil && create {
		node = addHookMember(hooks, event, &hujson.Array{})
		doc.hooks[event] = []hookGroup{}
	}
	if node == nil {
		return nil
	}
	return node.Value.(*hujson.Array)
}

func (doc *handlerDocument) handlerArray(pos handlerPosition) *hujson.Array {
	event := doc.eventArray(pos.event, false)
	group := event.Elements[pos.group].Value.(*hujson.Object)
	return hookMember(group, "hooks").Value.(*hujson.Array)
}

func literalHookNode(node hujson.Value) string {
	return (hujson.Value{Value: node.Value}).String()
}

func (doc *handlerDocument) rawHandler(pos handlerPosition) string {
	return literalHookNode(doc.handlerArray(pos).Elements[pos.handler])
}

func (doc *handlerDocument) rawGroup(pos handlerPosition) string {
	return literalHookNode(doc.eventArray(pos.event, false).Elements[pos.group])
}

func (doc *handlerDocument) swap(pos handlerPosition, key handlerKey, value hujson.Value) {
	array := doc.handlerArray(pos)
	array.Elements[pos.handler].Value = value.Value
	doc.hooks[pos.event][pos.group].Hooks[pos.handler] = key.handler
}

func (doc *handlerDocument) remove(pos handlerPosition) {
	groups := doc.hooks[pos.event]
	if len(groups[pos.group].Hooks) == 1 {
		array := doc.eventArray(pos.event, false)
		array.Elements = slices.Delete(array.Elements, pos.group, pos.group+1)
		doc.hooks[pos.event] = slices.Delete(groups, pos.group, pos.group+1)
		return
	}
	array := doc.handlerArray(pos)
	array.Elements = slices.Delete(array.Elements, pos.handler, pos.handler+1)
	groups[pos.group].Hooks = slices.Delete(groups[pos.group].Hooks, pos.handler, pos.handler+1)
}

func insertHookNode(array *hujson.Array, index int, value hujson.Value) {
	value.BeforeExtra, value.AfterExtra = nil, nil
	if len(array.Elements) > 0 {
		slot := min(index, len(array.Elements)-1)
		value.BeforeExtra = slices.Clone(array.Elements[slot].BeforeExtra)
	}
	array.Elements = slices.Insert(array.Elements, index, value)
}

func (doc *handlerDocument) insertGroup(pos handlerPosition, key handlerKey, value hujson.Value) {
	array := doc.eventArray(pos.event, true)
	insertHookNode(array, pos.group, value)
	doc.hooks[pos.event] = slices.Insert(doc.hooks[pos.event], pos.group, hookGroup{Matcher: key.matcher, Hooks: []hookHandler{key.handler}})
}

func (doc *handlerDocument) insertHandler(pos handlerPosition, key handlerKey, value hujson.Value) {
	insertHookNode(doc.handlerArray(pos), pos.handler, value)
	group := &doc.hooks[pos.event][pos.group]
	group.Hooks = slices.Insert(group.Hooks, pos.handler, key.handler)
}

func (doc *handlerDocument) finish(inputs handlerInputs, removeEmptyDocument bool, wanted handlerKey, count int) (aggregate.Document, error) {
	result := aggregate.ExistingDocument(doc.root.Pack())
	if removeEmptyDocument && len(doc.rootObject().Members) == 0 {
		result = aggregate.AbsentDocument()
	}
	actual, err := inputs.read(result)
	if err != nil {
		return aggregate.Document{}, err
	}
	if _, found := selectedHandler(actual, wanted); found != count {
		return aggregate.Document{}, fmt.Errorf("Hook patch read-back did not find the expected selected handler")
	}
	if (actual == nil) != (doc.hooks == nil) {
		return aggregate.Document{}, fmt.Errorf("Hook patch read-back changed the hooks container")
	}
	if actual != nil {
		expected, err := canonicalJSON(doc.hooks)
		if err != nil {
			return aggregate.Document{}, err
		}
		observed, err := canonicalJSON(actual)
		if err != nil || string(expected) != string(observed) {
			return aggregate.Document{}, fmt.Errorf("Hook patch read-back changed peer handlers or order")
		}
	}
	return result, nil
}

func parseHookNode(content string) (hujson.Value, error) {
	if !json.Valid([]byte(content)) {
		return hujson.Value{}, fmt.Errorf("Hook patch literal is not JSON")
	}
	return hujson.Parse([]byte(content))
}
