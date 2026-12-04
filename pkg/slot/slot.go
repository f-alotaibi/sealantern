package slot

import (
	"github.com/f-alotaibi/sealantern/pkg/material"
	"github.com/f-alotaibi/sealantern/pkg/nbt"
)

type SlotItem struct {
	Material   material.Material
	Amount     uint8
	Durability uint16
	NBT        nbt.Compound
}

func (item SlotItem) DisplayName() nbt.String {
	displayNBT, ok := item.NBT["display"].(nbt.Compound)
	if !ok || displayNBT == nil {
		return ""
	}
	displayName, ok := displayNBT["Name"].(nbt.String)
	if !ok {
		return ""
	}
	return displayName
}

func (item SlotItem) Lore() []nbt.String {
	displayNBT, ok := item.NBT["display"].(nbt.Compound)
	if !ok || displayNBT == nil {
		return []nbt.String{}
	}
	loreList, ok := displayNBT["Lore"].(nbt.List)
	if !ok {
		return []nbt.String{}
	}
	lore := make([]nbt.String, 0, len(loreList))
	for _, line := range loreList {
		s, ok := line.(nbt.String)
		if !ok {
			return []nbt.String{}
		}
		lore = append(lore, s)
	}
	return lore
}

func (item *SlotItem) SetDisplayName(displayName string) {
	displayNBT, ok := item.NBT["display"].(nbt.Compound)
	if !ok || displayNBT == nil {
		displayNBT = nbt.Compound{}
	}
	displayNBT["Name"] = nbt.String(displayName)
	item.NBT["display"] = displayNBT
}

func (item *SlotItem) SetLore(lore ...string) {
	displayNBT, ok := item.NBT["display"].(nbt.Compound)
	if !ok || displayNBT == nil {
		displayNBT = nbt.Compound{}
	}
	loreList := make(nbt.List, len(lore))
	for i, s := range lore {
		loreList[i] = nbt.String(s)
	}
	displayNBT["Lore"] = loreList
	item.NBT["display"] = displayNBT
}

func (item *SlotItem) SetCustomNBT(key string, tag nbt.Tag) {
	item.NBT[key] = tag
}
