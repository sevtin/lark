package utils

import (
	"strings"
)

func keyTag(key string) string {
	i := strings.IndexByte(key, '{')
	if i < 0 {
		return key
	}
	j := strings.IndexByte(key[i+1:], '}')
	if j < 0 {
		return key
	}
	if j == 0 { // "{}" 空标签
		return key
	}
	return key[i+1 : i+1+j]
}

// 生成 CRC16-CCITT (poly=0x1021, init=0x0000, 非反射) 的 256 项查找表
func makeCRC16Table(poly uint16) [256]uint16 {
	var tab [256]uint16
	for i := 0; i < 256; i++ {
		var crc uint16 = uint16(i) << 8
		for j := 0; j < 8; j++ {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ poly
			} else {
				crc <<= 1
			}
		}
		tab[i] = crc
	}
	return tab
}

var crc16Tab = makeCRC16Table(0x1021)

// CRC16-CCITT: 与 Redis Cluster 一致（非反射，init=0x0000，无 final xor）
func crc16CCITT(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		idx := byte((crc >> 8) ^ uint16(b)) // 高字节异或数据
		crc = (crc << 8) ^ crc16Tab[idx]
	}
	return crc
}

// 计算 Redis Cluster 槽位 [0,16383]
func ClusterSlot(key string) uint16 {
	tag := keyTag(key)
	return crc16CCITT([]byte(tag)) % RedisClusterSlots
}

// CRC16 computes CRC16-CCITT with the Redis Cluster parameters.
func CRC16(data []byte) uint16 { return crc16CCITT(data) }
