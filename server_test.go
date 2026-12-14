package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type stubRegionAnalyzer struct {
	results map[int64]RegionClusterResult
	errors  map[int64]error
}

type stubRegionFetcher struct {
	regions []Region
	err     error
}

func (a stubRegionAnalyzer) AnalyzeRegion(_ context.Context, regionID int64) (RegionClusterResult, error) {
	if err := a.errors[regionID]; err != nil {
		return RegionClusterResult{}, err
	}
	return a.results[regionID], nil
}

func (f stubRegionFetcher) ListRegions(_ context.Context) ([]Region, error) {
	return f.regions, f.err
}

func TestNewRegionAnalysisHandler(t *testing.T) {
	handler := NewRegionAnalysisHandler(stubRegionAnalyzer{
		results: map[int64]RegionClusterResult{
			17220: {
				RegionID: 17220,
				ClusterResult: ClusterResult{
					Connected:         false,
					ConnectedCells:    []string{"8828308281fffff", "882830828dfffff"},
					DisconnectedCells: []string{"882830828bfffff"},
				},
			},
		},
		errors: map[int64]error{17221: context.DeadlineExceeded},
	})

	request := httptest.NewRequest(http.MethodPost, "/analyze-regions", strings.NewReader(`{"regionIds":[17220,17221]}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	var response RegionAnalysisResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(response.Regions) != 2 {
		t.Fatalf("region result count = %d, want 2", len(response.Regions))
	}
	if got := response.Regions[0]; got.RegionID != 17220 || got.Connected || len(got.ClusteredCells) != 2 || len(got.UnclusteredCells) != 1 {
		t.Errorf("first region result = %+v, want cluster data for 17220", got)
	}
	if got := response.Regions[1]; got.RegionID != 17221 || got.Error == "" {
		t.Errorf("second region result = %+v, want error for 17221", got)
	}
}

func TestNewRegionAnalysisHandlerRejectsEmptyRegionIDs(t *testing.T) {
	handler := NewRegionAnalysisHandler(stubRegionAnalyzer{})
	request := httptest.NewRequest(http.MethodPost, "/analyze-regions", strings.NewReader(`{"regionIds":[]}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestNewAPIHandlerFiltersRegionsByRemark(t *testing.T) {
	district := "District"
	province := "Province"
	handler := NewAPIHandler(stubRegionAnalyzer{}, stubRegionFetcher{regions: []Region{
		{ID: 11100, Name: "Kandy", Remark: &district},
		{ID: 11000, Name: "Central", Remark: &province},
		{ID: 1, Name: "Airport"},
	}})

	request := httptest.NewRequest(http.MethodGet, "/regions?remark=dIsTrIcT", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if got := recorder.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want *", got)
	}
	var response struct {
		Data []Region `json:"data"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(response.Data) != 1 || response.Data[0].ID != 11100 {
		t.Errorf("filtered regions = %+v, want only Kandy", response.Data)
	}
}
