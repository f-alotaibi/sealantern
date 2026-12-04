// Package nbt reads and writes Minecraft's Named Binary Tag format.
//
// See https://minecraft.wiki/w/NBT_format for the format itself.
package nbt

import (
	"fmt"
)

// Type is a tag type ID as it appears on the wire.
type Type byte

const (
	TypeEnd Type = iota
	TypeByte
	TypeShort
	TypeInt
	TypeLong
	TypeFloat
	TypeDouble
	TypeByteArray
	TypeString
	TypeList
	TypeCompound
	TypeIntArray
	TypeLongArray
)

var typeNames = [...]string{
	"End", "Byte", "Short", "Int", "Long", "Float", "Double",
	"ByteArray", "String", "List", "Compound", "IntArray", "LongArray",
}

func (t Type) String() string {
	if int(t) < len(typeNames) {
		return typeNames[t]
	}
	return fmt.Sprintf("Type(%d)", byte(t))
}

// Tag is any NBT value.
type Tag interface {
	Type() Type
}

type (
	Byte      int8
	Short     int16
	Int       int32
	Long      int64
	Float     float32
	Double    float64
	ByteArray []int8
	String    string
	// List is a list of tags. All elements must have the same type;
	// an empty list is written with element type End.
	List      []Tag
	Compound  map[string]Tag
	IntArray  []int32
	LongArray []int64
)

func (Byte) Type() Type      { return TypeByte }
func (Short) Type() Type     { return TypeShort }
func (Int) Type() Type       { return TypeInt }
func (Long) Type() Type      { return TypeLong }
func (Float) Type() Type     { return TypeFloat }
func (Double) Type() Type    { return TypeDouble }
func (ByteArray) Type() Type { return TypeByteArray }
func (String) Type() Type    { return TypeString }
func (List) Type() Type      { return TypeList }
func (Compound) Type() Type  { return TypeCompound }
func (IntArray) Type() Type  { return TypeIntArray }
func (LongArray) Type() Type { return TypeLongArray }

// elemType reports the element type of l, or an error if the elements
// do not all share one type.
func (l List) elemType() (Type, error) {
	if len(l) == 0 {
		return TypeEnd, nil
	}
	t := l[0].Type()
	for i, e := range l[1:] {
		if e.Type() != t {
			return 0, fmt.Errorf("nbt: list element %d is %v, want %v", i+1, e.Type(), t)
		}
	}
	return t, nil
}
