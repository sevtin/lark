package obj

import "sync"

// RwMap 使用泛型定义，其中K和V分别代表键和值的类型。
type RwMap[K comparable, V any] struct {
	sync.RWMutex
	m map[K]V
}

// NewRwMap 创建并返回一个新的RwMap实例。
func NewRwMap[K comparable, V any]() *RwMap[K, V] {
	return &RwMap[K, V]{
		m: make(map[K]V),
	}
}

// Get 安全地返回键对应的值和是否存在的标志。
func (m *RwMap[K, V]) Get(k K) (V, bool) {
	m.RLock()
	defer m.RUnlock()
	v, existed := m.m[k]
	return v, existed
}

// Set 安全地设置键对应的值。
func (m *RwMap[K, V]) Set(k K, v V) {
	m.Lock()
	defer m.Unlock()
	m.m[k] = v
}

// Delete 安全地删除键对应的元素。
func (m *RwMap[K, V]) Delete(k K) {
	m.Lock()
	defer m.Unlock()
	delete(m.m, k)
}

// Len 返回映射中元素的数量。
func (m *RwMap[K, V]) Len() int {
	m.RLock()
	defer m.RUnlock()
	return len(m.m)
}

// Each 遍历映射中的每个元素，并对每个元素执行提供的函数f。
func (m *RwMap[K, V]) Each(f func(k K, v V) bool) {
	m.RLock()
	defer m.RUnlock()

	for k, v := range m.m {
		if !f(k, v) {
			return
		}
	}
}

func (m *RwMap[K, V]) GetValues(ks []K) []V {
	m.RLock()
	defer m.RUnlock()
	var (
		vs  []V
		key K
	)
	for _, key = range ks {
		val, ok := m.m[key]
		if ok {
			vs = append(vs, val)
		}
	}
	return vs
}
