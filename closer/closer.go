package closer

import (
	"context"
	"sync"
)

type Manager struct {
	ch chan struct{}
	wg sync.WaitGroup
}

func NewManager() *Manager {
	return &Manager{
		ch: make(chan struct{}),
		wg: sync.WaitGroup{},
	}
}
func (i *Manager) Wait() <-chan struct{} {
	return i.ch
}
func (i *Manager) Add() {
	i.wg.Add(1)
}
func (i *Manager) Close() {
	defer func() {
		_ = recover()
	}() //重复关闭
	close(i.ch)
}
func (i *Manager) Done() {
	i.wg.Done()
}
func (i *Manager) WaitAll(cancel context.CancelFunc) {
	<-i.ch
	i.wg.Wait()
	cancel() //注意，可能死锁
}
