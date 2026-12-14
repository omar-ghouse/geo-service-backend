package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// RegionAnalyzer is implemented by GeoServiceClient and allows the HTTP API to
// be tested without making calls to the geo-service.
type RegionAnalyzer interface {
	AnalyzeRegion(ctx context.Context, regionID int64) (RegionClusterResult, error)
}

// RegionFetcher is implemented by RegionServiceClient.
type RegionFetcher interface {
	ListRegions(ctx context.Context) ([]Region, error)
}

// AnalyzeRegionsRequest is the JSON body accepted by POST /analyze-regions.
type AnalyzeRegionsRequest struct {
	RegionIDs []int64 `json:"regionIds"`
}

// RegionAnalysisResponse is the JSON response returned by POST /analyze-regions.
type RegionAnalysisResponse struct {
	Regions []RegionAnalysis `json:"regions"`
}

// RegionAnalysis contains the cluster result for one requested region. An Error
// is set only if the geo-service call or H3 analysis failed for that region.
type RegionAnalysis struct {
	RegionID         int64    `json:"regionId"`
	Connected        bool     `json:"connected"`
	ClusteredCells   []string `json:"clusteredCells"`
	UnclusteredCells []string `json:"unclusteredCells"`
	Error            string   `json:"error,omitempty"`
}

// NewRegionAnalysisHandler creates an HTTP handler exposing POST
// /analyze-regions. Each requested region is returned independently, so a
// failure for one region does not discard successful results for the others.
func NewRegionAnalysisHandler(analyzer RegionAnalyzer) http.Handler {
	mux := http.NewServeMux()
	registerRegionAnalysisRoute(mux, analyzer)
	return withCORS(mux)
}

// NewAPIHandler creates the complete UI-facing API, including POST
// /analyze-regions and GET /regions?remark=<text>.
func NewAPIHandler(analyzer RegionAnalyzer, regionFetcher RegionFetcher) http.Handler {
	mux := http.NewServeMux()
	registerRegionAnalysisRoute(mux, analyzer)
	mux.HandleFunc("GET /regions", func(w http.ResponseWriter, r *http.Request) {
		if regionFetcher == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "region fetcher is not configured"})
			return
		}

		regions, err := regionFetcher.ListRegions(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, struct {
			Data []Region `json:"data"`
		}{Data: filterRegionsByRemark(regions, r.URL.Query().Get("remark"))})
	})
	return withCORS(mux)
}

func registerRegionAnalysisRoute(mux *http.ServeMux, analyzer RegionAnalyzer) {
	mux.HandleFunc("POST /analyze-regions", func(w http.ResponseWriter, r *http.Request) {
		if analyzer == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "region analyzer is not configured"})
			return
		}

		var request AnalyzeRegionsRequest
		decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("invalid request body: %v", err)})
			return
		}
		if len(request.RegionIDs) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "regionIds must contain at least one region ID"})
			return
		}

		response := RegionAnalysisResponse{Regions: make([]RegionAnalysis, 0, len(request.RegionIDs))}
		for _, regionID := range request.RegionIDs {
			result, err := analyzer.AnalyzeRegion(r.Context(), regionID)
			if err != nil {
				response.Regions = append(response.Regions, RegionAnalysis{RegionID: regionID, Error: err.Error()})
				continue
			}
			response.Regions = append(response.Regions, RegionAnalysis{
				RegionID:         result.RegionID,
				Connected:        result.Connected,
				ClusteredCells:   result.ConnectedCells,
				UnclusteredCells: result.DisconnectedCells,
			})
		}

		writeJSON(w, http.StatusOK, response)
	})
}

func filterRegionsByRemark(regions []Region, filter string) []Region {
	filter = strings.ToLower(strings.TrimSpace(filter))
	if filter == "" {
		return regions
	}

	filtered := make([]Region, 0)
	for _, region := range regions {
		if region.Remark != nil && strings.Contains(strings.ToLower(*region.Remark), filter) {
			filtered = append(filtered, region)
		}
	}
	return filtered
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
