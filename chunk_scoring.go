package getparty

import (
	"cmp"
	"container/heap"
	"log"
)

type chunkDatum struct {
	size    int
	reads   int
	failure bool
}

type chunkScore struct {
	size     int
	success  int
	failure  int
	weight   float64
	priority float64
	index    int
}

type priorityq []*chunkScore

func (pq priorityq) Len() int { return len(pq) }

func (pq priorityq) Less(i, j int) bool {
	return cmp.Less(pq[j].priority, pq[i].priority)
}

func (pq priorityq) Swap(i, j int) {
	pq[i], pq[j] = pq[j], pq[i]
	pq[i].index = i
	pq[j].index = j
}

func (pq *priorityq) Push(x any) {
	item := x.(*chunkScore)
	item.index = pq.Len()
	*pq = append(*pq, item)
}

func (pq *priorityq) Pop() any {
	old := *pq
	n := old.Len()
	item := old[n-1]
	old[n-1] = nil  // don't stop the GC from reclaiming the item eventually
	item.index = -1 // for safety
	*pq = old[0 : n-1]
	return item
}

func (pq *priorityq) update(item *chunkScore) {
	switch {
	case item.success != 0:
		total := item.success + item.failure
		rate := float64(item.success) / float64(total)
		item.priority = rate * item.weight
		heap.Fix(pq, item.index)
	case item.size != 8:
		// same as if success=1 and failure=1
		item.priority = item.weight / 2
		heap.Fix(pq, item.index)
	}
}

type chunkScoreServer <-chan scoreManagerQuery
type chunkScoreClient chan<- scoreManagerQuery

type scoreManagerCmd int

const (
	sm_put scoreManagerCmd = iota
	sm_get
)

type scoreManagerQuery struct {
	cmd  scoreManagerCmd
	data any
}

func newChunkScoreManager(logger *log.Logger) chunkScoreClient {
	ch := make(chan scoreManagerQuery, 1)
	server := chunkScoreServer(ch)
	go server.serve(logger)
	return chunkScoreClient(ch)
}

func (m chunkScoreServer) serve(logger *log.Logger) {
	scores := map[int]*chunkScore{
		8:  {weight: 1.00},
		16: {weight: 1.08},
		32: {weight: 1.16},
		64: {weight: 1.24},
	}

	pq := make(priorityq, len(scores))
	i := 0
	for k, v := range scores {
		v.size = k
		v.priority = v.weight
		v.index = i
		pq[i] = v
		i++
	}

	heap.Init(&pq)

	for req := range m {
		switch req.cmd {
		case sm_put:
			chunk := req.data.(chunkDatum)
			if score, ok := scores[chunk.size]; ok {
				if chunk.failure {
					score.failure++
				}
				score.success += chunk.reads
				pq.update(score)
			}
		case sm_get:
			ch := req.data.(chan int)
			ch <- pq[0].size
		}
	}

	for pq.Len() != 0 {
		logger.Printf("PQ: %+v", pq.Pop())
	}
}

func (m chunkScoreClient) put(item chunkDatum) {
	m <- scoreManagerQuery{cmd: sm_put, data: item}
}

func (m chunkScoreClient) get() chunkDatum {
	ch := make(chan int)
	m <- scoreManagerQuery{cmd: sm_get, data: ch}
	return chunkDatum{size: <-ch}
}
