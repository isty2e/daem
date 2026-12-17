package declaration

import "reflect"

func (SkillGroup) editorSchema(builder *editorSchemaBuilder) (*editorSchemaNode, error) {
	group, err := builder.object(reflect.TypeFor[SkillGroup]())
	if err != nil {
		return nil, err
	}

	// An empty list counts as omitted, so both keys may be present.
	group.AnyOf = []*editorSchemaNode{{Required: []string{"names"}}, {Required: []string{"include"}}}
	group.Description = "Set one nonempty list: names for explicit members or include for selectors. Each child name is its skill ID."
	group.Properties["include"].Description = "Select direct children with glob: or regex: patterns. Run daem lock to pick up new matches."
	group.Properties["exclude"].Description = "Remove matches from include. After relocking, apply may delete a previously managed skill."
	return group, nil
}

func (Source) editorSchema(builder *editorSchemaBuilder) (*editorSchemaNode, error) {
	return builder.object(reflect.TypeFor[Source]())
}

func sourceValueEditorSchema(builder *editorSchemaBuilder) (*editorSchemaNode, error) {
	table, err := builder.node(reflect.TypeFor[Source]())
	if err != nil {
		return nil, err
	}
	return &editorSchemaNode{AnyOf: []*editorSchemaNode{{Type: "string"}, table}}, nil
}

func (InstructionSource) editorSchema(builder *editorSchemaBuilder) (*editorSchemaNode, error) {
	return sourceValueEditorSchema(builder)
}

func (HookAssetSource) editorSchema(builder *editorSchemaBuilder) (*editorSchemaNode, error) {
	return sourceValueEditorSchema(builder)
}

func (AgentConfigSource) editorSchema(builder *editorSchemaBuilder) (*editorSchemaNode, error) {
	return sourceValueEditorSchema(builder)
}

func (MCPEnvReference) editorSchema(_ *editorSchemaBuilder) (*editorSchemaNode, error) {
	return &editorSchemaNode{
		Type: "object", Properties: map[string]*editorSchemaNode{"from_env": {Type: "string"}},
		AdditionalProperties: &editorSchemaAdditional{}, Required: []string{"from_env"},
		Description: "Symbolic environment reference. Values stay in the host environment, not this manifest.",
	}, nil
}
