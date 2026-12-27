package main

import (
	"fmt"
	"net/http"
	"sync"
)

type openCodeTransportPool struct {
	mu      sync.Mutex
	factory openCodeClientFactory
	clients map[string]*http.Client
}

func newOpenCodeTransportPool(factory openCodeClientFactory) *openCodeTransportPool {
	return &openCodeTransportPool{factory: factory, clients: make(map[string]*http.Client)}
}

func (p *openCodeTransportPool) ClientFor(route openCodeRoute) (*http.Client, error) {
	if p == nil || p.factory == nil {
		return nil, fmt.Errorf("OpenCode transport pool is unavailable")
	}
	key := route.key()
	p.mu.Lock()
	defer p.mu.Unlock()
	if client, ok := p.clients[key]; ok {
		return client, nil
	}
	client, err := p.factory(route)
	if err != nil {
		return nil, err
	}
	if client == nil {
		return nil, fmt.Errorf("OpenCode transport factory returned no client")
	}
	p.clients[key] = client
	return client, nil
}

func (p *openCodeTransportPool) CloseRoute(routeKey string) {
	if p == nil || routeKey == "" {
		return
	}
	p.mu.Lock()
	client := p.clients[routeKey]
	delete(p.clients, routeKey)
	p.mu.Unlock()
	closeOpenCodeIdleConnections(client)
}

func (p *openCodeTransportPool) CloseIdleConnections() {
	if p == nil {
		return
	}
	p.mu.Lock()
	clients := make([]*http.Client, 0, len(p.clients))
	for _, client := range p.clients {
		clients = append(clients, client)
	}
	p.clients = make(map[string]*http.Client)
	p.mu.Unlock()
	for _, client := range clients {
		closeOpenCodeIdleConnections(client)
	}
}

func closeOpenCodeIdleConnections(client *http.Client) {
	if client == nil {
		return
	}
	if closer, ok := client.Transport.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}
