package schematic

import (
	"bytes"
	"errors"
	"os"

	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/minecraft/world/chunk"
	"github.com/f-alotaibi/sealantern/minecraft/world/map_world"

	"github.com/seebs/nbt"
)

func LoadSchematic(file string) (*map_world.Map, error) {
	dat, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}

	br := bytes.NewReader(dat)
	tag, _, err := nbt.LoadCompressed(br)
	if err != nil {
		return nil, err
	}

	if tag.Type() != nbt.TypeCompound {
		return nil, errors.New("unknown nbt type")
	}

	c := tag.(nbt.Compound)

	materials := c["Materials"].(nbt.String)
	if materials.String() != "Alpha" {
		return nil, errors.New("incompatible schematic version")
	}

	width := int(c["Width"].(nbt.Short))
	height := int(c["Height"].(nbt.Short))
	length := int(c["Length"].(nbt.Short))

	m := &map_world.Map{
		Spawn:     world.Position{X: 0, Y: 0, Z: 0},
		Dimension: world.OVERWORLD,
		ChunkMap:  make(map[chunk.ChunkKey]*chunk.Chunk),
	}

	blocksArray := []int8(c["Blocks"].(nbt.ByteArray))
	data := []int8(c["Data"].(nbt.ByteArray))
	for x := 0; x < width; x++ {
		for z := 0; z < length; z++ {
			for y := 0; y < height; y++ {
				index := y*width*length + z*width + x
				if blocksArray[index] == 0 {
					continue
				}
				blockID := int16(uint8(blocksArray[index]))
				blockData := int16(uint8(data[index]))
				m.SetBlockByID(x, y, z, uint16(blockID<<4 | (blockData & 0xF)))
			}
		}
	}
	skyLight := m.Dimension == world.OVERWORLD
	
	for actualX := 0; actualX < width; actualX += 16 {
		for actualZ := 0; actualZ < length; actualZ += 16 {
			chunk := m.GetChunk(int32(actualX)/16, int32(actualZ)/16)
			chunk.Reload(skyLight)
		}
	}
	return m, nil
}
