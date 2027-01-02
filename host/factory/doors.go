package factory

import "sync"

type Doors struct {
	mu      sync.Mutex
	moved   sync.Cond
	Alone   bool
	Waiting int
	Inside  int
}

func (d *Doors) Hold() (free func()) {
	d.mu.Lock()
	if d.moved.L == nil {
		d.moved.L = &d.mu
	}
	return d.mu.Unlock
}

func (d *Doors) Lock() {
	defer d.Hold()()
	d.Waiting++
	for d.Alone || d.Inside != 0 {
		d.moved.Wait()
	}
	d.Waiting--
	d.Alone = true
}

func (d *Doors) TryLock() bool {
	defer d.Hold()()
	if d.Alone || d.Inside != 0 {
		return false
	}
	d.Alone = true
	return true
}

func (d *Doors) Unlock() {
	defer d.Hold()()
	d.Alone = false
	d.moved.Broadcast()
}

func (d *Doors) RLock() {
	defer d.Hold()()
	for d.Alone || d.Waiting != 0 {
		d.moved.Wait()
	}
	d.Inside++
}

func (d *Doors) RUnlock() {
	defer d.Hold()()
	d.Inside--
	d.moved.Broadcast()
}
