package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/uber/h3-go/v4"
)

const expectedResolution = 8

const defaultGeoServiceBaseURL = "http://geo-service-api.int.dev-mytaxi.com:8080"

//const defaultRegionServiceURL = "http://geo-service-api.int.stage-mytaxi.com:8080/region"

// ClusterResult describes the connected components in a group of H3 cells.
// ConnectedCells is the largest component; DisconnectedCells contains all other
// submitted cells. Components retains every component for callers that need to
// handle more than two disconnected groups.
type ClusterResult struct {
	Connected         bool
	ConnectedCells    []string
	DisconnectedCells []string
	Components        [][]string
}

// RegionClusterResult associates a cluster analysis with its source region.
type RegionClusterResult struct {
	RegionID int64
	ClusterResult
}

// GeoServiceClient fetches H3 cells from the geo-service.
type GeoServiceClient struct {
	BaseURL    string
	HTTPClient *http.Client
}

// Region is a region returned by the stage geo-service.
type Region struct {
	ID     int64   `json:"id"`
	Name   string  `json:"name"`
	Remark *string `json:"remark"`
}

// RegionServiceClient fetches the available regions from the stage geo-service.
type RegionServiceClient struct {
	URL        string
	HTTPClient *http.Client
}

// NewRegionServiceClient creates a client for the stage region endpoint. Pass
// nil to use the default endpoint and a ten-second HTTP timeout.
func NewRegionServiceClient(httpClient *http.Client) *RegionServiceClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	serviceURL := os.Getenv("REGION_SERVICE_URL")
	if serviceURL == "" {
		serviceURL = defaultGeoServiceBaseURL + "/region"
	}
	return &RegionServiceClient{URL: serviceURL, HTTPClient: httpClient}
}

// ListRegions returns every region from the stage geo-service.
func (c *RegionServiceClient) ListRegions(ctx context.Context) ([]Region, error) {
	if c == nil || c.HTTPClient == nil {
		return nil, fmt.Errorf("region-service HTTP client is nil")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return nil, fmt.Errorf("create regions request: %w", err)
	}
	response, err := c.HTTPClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("fetch regions: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 4<<10))
		if readErr != nil {
			return nil, fmt.Errorf("read region-service error response: %w", readErr)
		}
		return nil, fmt.Errorf("fetch regions: unexpected HTTP status %s: %s", response.Status, strings.TrimSpace(string(body)))
	}

	var payload struct {
		Data []Region `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode regions: %w", err)
	}
	return payload.Data, nil
}

// NewGeoServiceClient creates a client for the geo-service endpoint. Pass nil
// to use the standard internal geo-service URL and a ten-second HTTP timeout.
func NewGeoServiceClient(httpClient *http.Client) *GeoServiceClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &GeoServiceClient{
		BaseURL:    defaultGeoServiceBaseURL,
		HTTPClient: httpClient,
	}
}

// AnalyzeRegion fetches the region's H3 cells and reports whether they form one
// connected cluster. The response's RegionID is always the requested region ID.
func (c *GeoServiceClient) AnalyzeRegion(ctx context.Context, regionID int64) (RegionClusterResult, error) {
	if c == nil {
		return RegionClusterResult{}, fmt.Errorf("geo-service client is nil")
	}
	if c.HTTPClient == nil {
		return RegionClusterResult{}, fmt.Errorf("geo-service HTTP client is nil")
	}

	baseURL, err := url.Parse(c.BaseURL)
	if err != nil {
		return RegionClusterResult{}, fmt.Errorf("parse geo-service base URL: %w", err)
	}
	baseURL.Path = strings.TrimRight(baseURL.Path, "/") + "/h3/cells/" + strconv.FormatInt(regionID, 10)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL.String(), nil)
	if err != nil {
		return RegionClusterResult{}, fmt.Errorf("create region cells request: %w", err)
	}
	response, err := c.HTTPClient.Do(request)
	if err != nil {
		return RegionClusterResult{}, fmt.Errorf("fetch H3 cells for region %d: %w", regionID, err)
	}
	defer response.Body.Close()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 4<<10))
		if readErr != nil {
			return RegionClusterResult{}, fmt.Errorf("read geo-service error response: %w", readErr)
		}
		return RegionClusterResult{}, fmt.Errorf("fetch H3 cells for region %d: unexpected HTTP status %s: %s", regionID, response.Status, strings.TrimSpace(string(body)))
	}

	var payload struct {
		Data []string `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return RegionClusterResult{}, fmt.Errorf("decode H3 cells for region %d: %w", regionID, err)
	}

	cluster, err := AnalyzeCellCluster(payload.Data)
	if err != nil {
		return RegionClusterResult{}, fmt.Errorf("analyze H3 cells for region %d: %w", regionID, err)
	}
	return RegionClusterResult{RegionID: regionID, ClusterResult: cluster}, nil
}

// AnalyzeCellCluster validates resolution-8 H3 cell IDs and separates them
// into edge-connected components. Cells that only meet at a corner are not
// neighbors. Duplicate IDs are ignored; empty input is not a cluster.
func AnalyzeCellCluster(cellIDs []string) (ClusterResult, error) {
	cells := make(map[h3.Cell]struct{}, len(cellIDs))
	orderedCells := make([]h3.Cell, 0, len(cellIDs))
	for _, id := range cellIDs {
		cell := h3.CellFromString(id)
		if !cell.IsValid() {
			return ClusterResult{}, fmt.Errorf("invalid H3 cell ID %q", id)
		}
		if cell.Resolution() != expectedResolution {
			return ClusterResult{}, fmt.Errorf("H3 cell %q has resolution %d; expected %d", id, cell.Resolution(), expectedResolution)
		}
		if _, alreadyAdded := cells[cell]; alreadyAdded {
			continue
		}
		cells[cell] = struct{}{}
		orderedCells = append(orderedCells, cell)
	}

	if len(cells) == 0 {
		return ClusterResult{ConnectedCells: []string{}, DisconnectedCells: []string{}, Components: [][]string{}}, nil
	}

	// GridDisk(1) contains the cell itself and every edge-sharing neighbor,
	// and safely handles pentagons.
	visited := make(map[h3.Cell]struct{}, len(cells))
	components := make([][]h3.Cell, 0)
	for _, start := range orderedCells {
		if _, alreadyVisited := visited[start]; alreadyVisited {
			continue
		}

		component := make(map[h3.Cell]struct{})
		queue := []h3.Cell{start}
		visited[start] = struct{}{}
		component[start] = struct{}{}
		for len(queue) > 0 {
			cell := queue[0]
			queue = queue[1:]

			neighbors, err := cell.GridDisk(1)
			if err != nil {
				return ClusterResult{}, fmt.Errorf("find neighbors for %s: %w", cell, err)
			}
			for _, neighbor := range neighbors {
				if _, isInputCell := cells[neighbor]; !isInputCell {
					continue
				}
				if _, alreadyVisited := visited[neighbor]; alreadyVisited {
					continue
				}
				visited[neighbor] = struct{}{}
				component[neighbor] = struct{}{}
				queue = append(queue, neighbor)
			}
		}

		// Return cells in caller input order rather than the arbitrary order from
		// H3's neighbor traversal.
		componentCells := make([]h3.Cell, 0, len(component))
		for _, cell := range orderedCells {
			if _, belongsToComponent := component[cell]; belongsToComponent {
				componentCells = append(componentCells, cell)
			}
		}
		components = append(components, componentCells)
	}

	largest := 0
	for index := 1; index < len(components); index++ {
		if len(components[index]) > len(components[largest]) {
			largest = index
		}
	}

	result := ClusterResult{
		Connected:         len(components) == 1,
		ConnectedCells:    make([]string, 0, len(components[largest])),
		DisconnectedCells: make([]string, 0, len(cells)-len(components[largest])),
		Components:        make([][]string, 0, len(components)),
	}
	for index, component := range components {
		componentIDs := make([]string, 0, len(component))
		for _, cell := range component {
			componentIDs = append(componentIDs, cell.String())
		}
		result.Components = append(result.Components, componentIDs)
		if index == largest {
			result.ConnectedCells = componentIDs
		} else {
			result.DisconnectedCells = append(result.DisconnectedCells, componentIDs...)
		}
	}

	return result, nil
}

// CellIDsFormOneCluster is a convenience wrapper when only the status is needed.
func CellIDsFormOneCluster(cellIDs []string) (bool, error) {
	result, err := AnalyzeCellCluster(cellIDs)
	return result.Connected, err
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           NewAPIHandler(NewGeoServiceClient(nil), NewRegionServiceClient(nil)),
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("region cluster API listening on http://localhost:%s", port)
	log.Fatal(server.ListenAndServe())
}
