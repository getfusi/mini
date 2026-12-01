package main

import (
	"context"
	"net/http"

	"github.com/getfusi/mini/internal/catalog"
)

type catalogSource struct {
	client *http.Client
	url    string
}

func publishedCatalogSource() catalogSource {
	return catalogSource{client: catalog.NewFetchClient(), url: catalog.PublishedURL}
}

func (s catalogSource) entries() ([]catalog.Entry, error) {
	c, err := s.load()
	return c.Entries, err
}

func (s catalogSource) load() (catalog.Catalog, error) {
	builtIn, err := catalog.Load()
	if err != nil {
		return catalog.Catalog{}, err
	}
	if published, err := catalog.Fetch(context.Background(), s.client, s.url); err == nil {
		return catalog.PinHosts(published, builtIn), nil
	}
	return builtIn, nil
}
