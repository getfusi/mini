package transport

import "sync"

type pendingMap struct {
	mu sync.Mutex
	m  map[int64]chan *Response
}

func newPendingMap() pendingMap {
	return pendingMap{m: make(map[int64]chan *Response)}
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

func (p *pendingMap) deliver(id int64, resp *Response) {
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
