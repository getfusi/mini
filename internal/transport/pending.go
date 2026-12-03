package transport

import "sync"

type pendingMap struct {
	mu sync.Mutex
	m  map[any]chan *Response
}

func newPendingMap() pendingMap {
	return pendingMap{m: make(map[any]chan *Response)}
}

func (p *pendingMap) register(id int64) chan *Response {
	ch := make(chan *Response, 1)
	p.mu.Lock()
	p.m[id] = ch
	p.mu.Unlock()
	return ch
}

func (p *pendingMap) remove(id int64) bool {
	p.mu.Lock()
	_, ok := p.m[id]
	delete(p.m, id)
	p.mu.Unlock()
	return ok
}

func (p *pendingMap) deliver(rawID any, resp *Response) {
	id := normalizeID(rawID)
	p.mu.Lock()
	ch, ok := p.m[id]
	if ok {
		delete(p.m, id)
	}
	p.mu.Unlock()
	if ok {
		ch <- resp
	}
}
