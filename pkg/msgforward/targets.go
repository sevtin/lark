// Package msgforward 定义批量转发的有界目标解析和稳定子请求身份。
package msgforward

import (
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"

	"github.com/bytedance/sonic"
)

const (
	// MaxTargets 是单任务输入目标项上限。
	MaxTargets = 100000
	// MaxSourceItems 沿用单会话合并转发的源引用上限。
	MaxSourceItems = 100
	// BatchSize 是权限查询、MQ批次及事务的目标上限。
	BatchSize = 500
	// MaxCompressedBytes 限制gzip原始字节，单位字节。
	MaxCompressedBytes = 2 * 1024 * 1024
	// MaxEncodedBytes 是对应标准Base64的最大字符数。
	MaxEncodedBytes = (MaxCompressedBytes + 2) / 3 * 4
	// MaxDecodedBytes 限制解压后的JSON字节。
	MaxDecodedBytes = 8 * 1024 * 1024
)

type Target struct {
	ConvID   uint64 `json:"conv_id,string"`
	ConvType uint32 `json:"conv_type"`
}
type TargetGroup struct {
	ConvType uint32   `json:"conv_type"`
	ConvIDs  []string `json:"conv_ids"`
}

// DecodeTargets 同时限制压缩字节、解压字节、输入元素及唯一目标数。
func DecodeTargets(encoded string) ([]Target, error) {
	if len(encoded) > MaxEncodedBytes {
		return nil, fmt.Errorf("压缩目标列表过大")
	}
	compressed, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(compressed) > MaxCompressedBytes {
		return nil, fmt.Errorf("目标列表Base64不合法或过大")
	}
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("目标列表gzip不合法: %w", err)
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, MaxDecodedBytes+1))
	if err != nil {
		return nil, fmt.Errorf("解压目标列表: %w", err)
	}
	if len(data) > MaxDecodedBytes {
		return nil, fmt.Errorf("解压目标列表过大")
	}
	var groups []TargetGroup
	if err := sonic.Unmarshal(data, &groups); err != nil {
		return nil, fmt.Errorf("目标列表JSON不合法: %w", err)
	}
	targets := make(map[uint64]uint32)
	count := 0
	for _, group := range groups {
		if group.ConvType < 1 || group.ConvType > 3 || len(group.ConvIDs) == 0 {
			return nil, fmt.Errorf("目标会话类型或数组不合法")
		}
		count += len(group.ConvIDs)
		if count > MaxTargets {
			return nil, fmt.Errorf("目标会话最多%d个", MaxTargets)
		}
		for _, value := range group.ConvIDs {
			id, err := strconv.ParseUint(value, 10, 64)
			if err != nil || id == 0 || strconv.FormatUint(id, 10) != value {
				return nil, fmt.Errorf("目标会话ID不合法")
			}
			if typ, ok := targets[id]; ok && typ != group.ConvType {
				return nil, fmt.Errorf("同一会话类型冲突")
			}
			targets[id] = group.ConvType
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("目标会话不能为空")
	}
	result := make([]Target, 0, len(targets))
	for id, typ := range targets {
		result = append(result, Target{ConvID: id, ConvType: typ})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ConvID < result[j].ConvID })
	return result, nil
}

// ChildUUID 对任务与目标生成稳定UUID，跨批次重投及进程重启不变。
func ChildUUID(taskID string, convID uint64) string {
	namespaceURL := [16]byte{0x6b, 0xa7, 0xb8, 0x11, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}
	hash := sha1.New()
	_, _ = hash.Write(namespaceURL[:])
	_, _ = hash.Write([]byte("swallow/batch-forward/" + taskID + "/" + strconv.FormatUint(convID, 10)))
	sum := hash.Sum(nil)
	sum[6] = sum[6]&0x0f | 0x50
	sum[8] = sum[8]&0x3f | 0x80
	value := hex.EncodeToString(sum[:16])
	return value[:8] + "-" + value[8:12] + "-" + value[12:16] + "-" + value[16:20] + "-" + value[20:]
}

var taskUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func ValidTaskID(value string) bool { return taskUUID.MatchString(value) }
