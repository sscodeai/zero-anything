// Package descread extracts field types from a compiled proto descriptor.
//
// This is ground truth for the numeric-width question. It is deliberately NOT part of the
// inference path: a real migration has no descriptor (that is the whole reason inference
// exists). It lives here so the audit can measure inference quality against reality instead of
// against a plausible-looking guess.
package descread

import (
	"fmt"
	"os"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

// NumericFieldsFull reads every numeric field keyed by "Message.field".
//
// The leaf-keyed form above exists for the demo audit, where the draft's message names do not
// match the descriptor's. A benchmark over a whole corpus needs the full path, because the same
// leaf name appears in many messages with different types ("count", "size", "value") and
// collapsing them would hide exactly the ambiguity worth measuring.
func NumericFieldsFull(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var fds descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(b, &fds); err != nil {
		return nil, fmt.Errorf("parse descriptor set: %w", err)
	}
	out := map[string]string{}
	for _, f := range fds.GetFile() {
		for _, m := range f.GetMessageType() {
			walkFull("", m, out)
		}
	}
	return out, nil
}

func walkFull(prefix string, m *descriptorpb.DescriptorProto, out map[string]string) {
	name := m.GetName()
	if prefix != "" {
		name = prefix + "." + name
	}
	for _, f := range m.GetField() {
		if kind, ok := scalarName(f.GetType()); ok {
			out[name+"."+f.GetName()] = kind
		}
	}
	for _, nested := range m.GetNestedType() {
		walkFull(name, nested, out)
	}
}

// NumericFields reads every numeric field from a FileDescriptorSet, keyed by LEAF field name.
//
// Keying on the leaf rather than "Message.field" is deliberate: the audit compares against a
// draft whose message names come from friendly route spellings, so only the field name is
// stable. A leaf declared with different types in two messages is dropped, so the audit skips
// it rather than silently picking one.
func NumericFields(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var fds descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(b, &fds); err != nil {
		return nil, fmt.Errorf("parse descriptor set: %w", err)
	}

	leaf := map[string]string{}
	conflict := map[string]bool{}
	for _, f := range fds.GetFile() {
		for _, m := range f.GetMessageType() {
			walk("", m, leaf, conflict)
		}
	}
	for k := range conflict {
		delete(leaf, k)
	}
	return leaf, nil
}

func walk(prefix string, m *descriptorpb.DescriptorProto, out map[string]string, conflict map[string]bool) {
	name := m.GetName()
	if prefix != "" {
		name = prefix + "." + name
	}
	for _, f := range m.GetField() {
		kind, ok := scalarName(f.GetType())
		if !ok {
			continue
		}
		leafName := f.GetName()
		if prev, seen := out[leafName]; seen && prev != kind {
			conflict[leafName] = true
			continue
		}
		out[leafName] = kind
	}
	for _, nested := range m.GetNestedType() {
		walk(name, nested, out, conflict)
	}
}

// scalarName maps the descriptor enum onto the proto spelling a human would write.
func scalarName(t descriptorpb.FieldDescriptorProto_Type) (string, bool) {
	switch t {
	case descriptorpb.FieldDescriptorProto_TYPE_INT32:
		return "int32", true
	case descriptorpb.FieldDescriptorProto_TYPE_INT64:
		return "int64", true
	case descriptorpb.FieldDescriptorProto_TYPE_UINT32:
		return "uint32", true
	case descriptorpb.FieldDescriptorProto_TYPE_UINT64:
		return "uint64", true
	case descriptorpb.FieldDescriptorProto_TYPE_SINT32:
		return "sint32", true
	case descriptorpb.FieldDescriptorProto_TYPE_SINT64:
		return "sint64", true
	case descriptorpb.FieldDescriptorProto_TYPE_DOUBLE:
		return "double", true
	case descriptorpb.FieldDescriptorProto_TYPE_FLOAT:
		return "float", true
	case descriptorpb.FieldDescriptorProto_TYPE_FIXED32:
		return "fixed32", true
	case descriptorpb.FieldDescriptorProto_TYPE_FIXED64:
		return "fixed64", true
	case descriptorpb.FieldDescriptorProto_TYPE_SFIXED32:
		return "sfixed32", true
	case descriptorpb.FieldDescriptorProto_TYPE_SFIXED64:
		return "sfixed64", true
	}
	return "", false
}
