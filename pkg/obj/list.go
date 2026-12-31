package obj

// Element represents a node in the list
type Element[T any] struct {
	Value T
	prev  *Element[T]
	next  *Element[T]
}

func (e *Element[T]) Next() *Element[T] {
	return e.next
}

func (e *Element[T]) Prev() *Element[T] {
	return e.prev
}

// List represents a doubly linked list
type List[T any] struct {
	head *Element[T]
	tail *Element[T]
	size int
}

// NewList creates and returns a new empty list
func NewList[T any]() *List[T] {
	return &List[T]{}
}

// PushFront adds a value at the front
func (l *List[T]) PushFront(value T) *Element[T] {
	newEle := &Element[T]{Value: value}
	if l.head == nil {
		l.head = newEle
		l.tail = newEle
	} else {
		newEle.next = l.head
		l.head.prev = newEle
		l.head = newEle
	}
	l.size++
	return newEle
}

// PushBack adds a value at the back
func (l *List[T]) PushBack(value T) *Element[T] {
	newEle := &Element[T]{Value: value}
	if l.tail == nil {
		l.head = newEle
		l.tail = newEle
	} else {
		l.tail.next = newEle
		newEle.prev = l.tail
		l.tail = newEle
	}
	l.size++
	return newEle
}

// Front returns the first element
func (l *List[T]) Front() *Element[T] {
	return l.head
}

// Back returns the last element
func (l *List[T]) Back() *Element[T] {
	return l.tail
}

// InsertBefore inserts value before mark
func (l *List[T]) InsertBefore(newVal T, mark *Element[T]) *Element[T] {
	if mark == nil {
		return nil
	}
	if mark == l.head {
		return l.PushFront(newVal)
	}
	newEle := &Element[T]{Value: newVal}
	mark.prev.next = newEle
	newEle.prev = mark.prev
	newEle.next = mark
	mark.prev = newEle
	l.size++
	return newEle
}

// InsertAfter inserts value after mark
func (l *List[T]) InsertAfter(newVal T, mark *Element[T]) *Element[T] {
	if mark == nil {
		return nil
	}
	if mark == l.tail {
		return l.PushBack(newVal)
	}
	newEle := &Element[T]{Value: newVal}
	mark.next.prev = newEle
	newEle.next = mark.next
	newEle.prev = mark
	mark.next = newEle
	l.size++
	return newEle
}

// Remove deletes the specified element
func (l *List[T]) Remove(ele *Element[T]) {
	if ele == nil || l.head == nil {
		return
	}
	if ele == l.head {
		l.head = ele.next
		if l.head != nil {
			l.head.prev = nil
		}
	} else {
		ele.prev.next = ele.next
	}
	if ele == l.tail {
		l.tail = ele.prev
		if l.tail != nil {
			l.tail.next = nil
		}
	} else {
		ele.next.prev = ele.prev
	}
	ele.next = nil
	ele.prev = nil
	l.size--
}

// Clear clears the entire list
func (l *List[T]) Clear() {
	l.head = nil
	l.tail = nil
	l.size = 0
}

// Len returns the number of elements in the list
func (l *List[T]) Len() int {
	return l.size
}
