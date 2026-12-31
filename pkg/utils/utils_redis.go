package utils

import "fmt"

const RedisClusterSlots = 16384

func RedisHashTag(value any) string { return fmt.Sprintf("{%v}", value) }
