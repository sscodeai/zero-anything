package descread

import (
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

func fieldDescriptor(name string, typ descriptorpb.FieldDescriptorProto_Type) *descriptorpb.FieldDescriptorProto {
	return &descriptorpb.FieldDescriptorProto{
		Name:   proto.String(name),
		Number: proto.Int32(1),
		Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:   typ.Enum(),
	}
}

func descriptorFile(t *testing.T, fds *descriptorpb.FileDescriptorSet) string {
	t.Helper()
	b, err := proto.Marshal(fds)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "set.desc")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestNumericFieldsFullAndLeaf(t *testing.T) {
	fds := &descriptorpb.FileDescriptorSet{File: []*descriptorpb.FileDescriptorProto{{
		Name:    proto.String("test.proto"),
		Package: proto.String("test"),
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: proto.String("Outer"),
				Field: []*descriptorpb.FieldDescriptorProto{
					fieldDescriptor("id", descriptorpb.FieldDescriptorProto_TYPE_INT64),
					fieldDescriptor("label", descriptorpb.FieldDescriptorProto_TYPE_STRING),
					fieldDescriptor("score", descriptorpb.FieldDescriptorProto_TYPE_FLOAT),
					fieldDescriptor("count", descriptorpb.FieldDescriptorProto_TYPE_INT32),
				},
				NestedType: []*descriptorpb.DescriptorProto{{
					Name: proto.String("Inner"),
					Field: []*descriptorpb.FieldDescriptorProto{
						fieldDescriptor("ratio", descriptorpb.FieldDescriptorProto_TYPE_DOUBLE),
						fieldDescriptor("fixed", descriptorpb.FieldDescriptorProto_TYPE_FIXED64),
					},
				}},
			},
			{
				Name: proto.String("Second"),
				Field: []*descriptorpb.FieldDescriptorProto{
					fieldDescriptor("id", descriptorpb.FieldDescriptorProto_TYPE_UINT32),
					fieldDescriptor("amount", descriptorpb.FieldDescriptorProto_TYPE_INT32),
					fieldDescriptor("count", descriptorpb.FieldDescriptorProto_TYPE_INT32),
				},
			},
		},
	}}}
	path := descriptorFile(t, fds)

	full, err := NumericFieldsFull(path)
	if err != nil {
		t.Fatalf("NumericFieldsFull: %v", err)
	}
	wantFull := map[string]string{
		"Outer.id":          "int64",
		"Outer.score":       "float",
		"Outer.count":       "int32",
		"Outer.Inner.ratio": "double",
		"Outer.Inner.fixed": "fixed64",
		"Second.id":         "uint32",
		"Second.amount":     "int32",
		"Second.count":      "int32",
	}
	if len(full) != len(wantFull) {
		t.Fatalf("NumericFieldsFull = %v, want %v", full, wantFull)
	}
	for k, want := range wantFull {
		if got := full[k]; got != want {
			t.Errorf("full[%q] = %q, want %q", k, got, want)
		}
	}
	if _, ok := full["Outer.label"]; ok {
		t.Error("non-numeric string field appeared in full map")
	}

	leaf, err := NumericFields(path)
	if err != nil {
		t.Fatalf("NumericFields: %v", err)
	}
	// id has conflicting types across messages, so the leaf form drops it.
	if _, ok := leaf["id"]; ok {
		t.Errorf("conflicting leaf id was kept: %v", leaf)
	}
	wantLeaf := map[string]string{
		"score":  "float",
		"count":  "int32",
		"ratio":  "double",
		"fixed":  "fixed64",
		"amount": "int32",
	}
	if len(leaf) != len(wantLeaf) {
		t.Fatalf("NumericFields = %v, want %v", leaf, wantLeaf)
	}
	for k, want := range wantLeaf {
		if got := leaf[k]; got != want {
			t.Errorf("leaf[%q] = %q, want %q", k, got, want)
		}
	}
}

func TestNumericFieldsRejectsBadInput(t *testing.T) {
	if _, err := NumericFields(filepath.Join(t.TempDir(), "missing.desc")); err == nil {
		t.Error("missing file succeeded, want error")
	}
	if _, err := NumericFieldsFull(filepath.Join(t.TempDir(), "missing.desc")); err == nil {
		t.Error("missing file succeeded for full scan, want error")
	}
	bad := filepath.Join(t.TempDir(), "bad.desc")
	if err := os.WriteFile(bad, []byte("not a descriptor"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NumericFields(bad); err == nil {
		t.Error("invalid descriptor succeeded, want error")
	}
	if _, err := NumericFieldsFull(bad); err == nil {
		t.Error("invalid descriptor succeeded for full scan, want error")
	}
}

func TestScalarNameMappings(t *testing.T) {
	want := map[descriptorpb.FieldDescriptorProto_Type]string{
		descriptorpb.FieldDescriptorProto_TYPE_INT32:    "int32",
		descriptorpb.FieldDescriptorProto_TYPE_INT64:    "int64",
		descriptorpb.FieldDescriptorProto_TYPE_UINT32:   "uint32",
		descriptorpb.FieldDescriptorProto_TYPE_UINT64:   "uint64",
		descriptorpb.FieldDescriptorProto_TYPE_SINT32:   "sint32",
		descriptorpb.FieldDescriptorProto_TYPE_SINT64:   "sint64",
		descriptorpb.FieldDescriptorProto_TYPE_DOUBLE:   "double",
		descriptorpb.FieldDescriptorProto_TYPE_FLOAT:    "float",
		descriptorpb.FieldDescriptorProto_TYPE_FIXED32:  "fixed32",
		descriptorpb.FieldDescriptorProto_TYPE_FIXED64:  "fixed64",
		descriptorpb.FieldDescriptorProto_TYPE_SFIXED32: "sfixed32",
		descriptorpb.FieldDescriptorProto_TYPE_SFIXED64: "sfixed64",
	}
	for typ, name := range want {
		got, ok := scalarName(typ)
		if !ok || got != name {
			t.Errorf("scalarName(%v) = %q, %v; want %q, true", typ, got, ok, name)
		}
	}
	for _, typ := range []descriptorpb.FieldDescriptorProto_Type{
		descriptorpb.FieldDescriptorProto_TYPE_STRING,
		descriptorpb.FieldDescriptorProto_TYPE_MESSAGE,
		descriptorpb.FieldDescriptorProto_TYPE_ENUM,
		descriptorpb.FieldDescriptorProto_TYPE_BYTES,
		descriptorpb.FieldDescriptorProto_TYPE_BOOL,
		descriptorpb.FieldDescriptorProto_TYPE_GROUP,
	} {
		if got, ok := scalarName(typ); ok {
			t.Errorf("scalarName(%v) = %q, true; want false", typ, got)
		}
	}
}

func TestDemoDescriptorNumericFields(t *testing.T) {
	path := filepath.Join("..", "..", "testdata", "demo.desc")
	fields, err := NumericFields(path)
	if err != nil {
		t.Fatalf("NumericFields(demo): %v", err)
	}
	if len(fields) == 0 {
		t.Fatal("demo descriptor has no numeric fields")
	}
	if got := fields["units"]; got != "int64" {
		t.Errorf("demo units = %q, want int64", got)
	}
	if got := fields["nanos"]; got != "int32" {
		t.Errorf("demo nanos = %q, want int32", got)
	}
}
