package gateway

type schedule []*entry

func (q schedule) Len() int { return len(q) }
func (q schedule) Less(i, j int) bool {
	if !q[i].next.Equal(q[j].next) {
		return q[i].next.Before(q[j].next)
	}
	if q[i].suspect != q[j].suspect {
		return q[i].suspect
	}
	return !q[i].restoredUntil.IsZero() && q[j].restoredUntil.IsZero()
}
func (q schedule) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].queueIndex, q[j].queueIndex = i+1, j+1
}
func (q *schedule) Push(value any) {
	n := value.(*entry)
	*q = append(*q, n)
	n.queueIndex = len(*q)
}
func (q *schedule) Pop() any {
	items := *q
	n := items[len(items)-1]
	n.queueIndex = 0
	items[len(items)-1] = nil
	*q = items[:len(items)-1]
	return n
}
