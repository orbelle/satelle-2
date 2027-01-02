package host

import "sync"

type doors struct {
	mu      sync.Mutex
	moved   sync.Cond
	alone   bool
	waiting int
	inside  int
}

func (d *doors) hold() (free func()) {
	d.mu.Lock()
	if d.moved.L == nil {
		d.moved.L = &d.mu
	}
	return d.mu.Unlock
}

func (d *doors) Lock() {
	defer d.hold()()
	d.waiting++
	for d.alone || d.inside != 0 {
		d.moved.Wait()
	}
	d.waiting--
	d.alone = true
}

func (d *doors) TryLock() bool {
	defer d.hold()()
	if d.alone || d.inside != 0 {
		return false
	}
	d.alone = true
	return true
}

func (d *doors) Unlock() {
	defer d.hold()()
	d.alone = false
	d.moved.Broadcast()
}

func (d *doors) RLock() {
	defer d.hold()()
	for d.alone || d.waiting != 0 {
		d.moved.Wait()
	}
	d.inside++
}

func (d *doors) RUnlock() {
	defer d.hold()()
	d.inside--
	d.moved.Broadcast()
}
