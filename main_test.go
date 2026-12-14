package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/uber/h3-go/v4"
)

func TestCellIDsFormOneCluster(t *testing.T) {
	origin, err := h3.LatLngToCell(h3.NewLatLng(37.7749, -122.4194), expectedResolution)
	if err != nil {
		t.Fatalf("create origin: %v", err)
	}
	disk, err := origin.GridDisk(3)
	if err != nil {
		t.Fatalf("create disk: %v", err)
	}

	tests := []struct {
		name  string
		cells []string
		want  bool
	}{
		{
			name:  "adjacent cells form one cluster",
			cells: []string{disk[0].String(), disk[1].String(), disk[2].String(), disk[2].String()},
			want:  true,
		},
		{
			name:  "cells with no connecting input cells form separate clusters",
			cells: []string{disk[0].String(), disk[len(disk)-1].String()},
			want:  false,
		},
		{
			name: "empty input is not a cluster",
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CellIDsFormOneCluster(tt.cells)
			if err != nil {
				t.Fatalf("CellIDsFormOneCluster() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("CellIDsFormOneCluster() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAnalyzeCellClusterSeparatesComponents(t *testing.T) {
	origin, err := h3.LatLngToCell(h3.NewLatLng(37.7749, -122.4194), expectedResolution)
	if err != nil {
		t.Fatalf("create origin: %v", err)
	}
	disk, err := origin.GridDisk(3)
	if err != nil {
		t.Fatalf("create disk: %v", err)
	}

	result, err := AnalyzeCellCluster([]string{
		disk[0].String(), disk[1].String(), disk[2].String(), disk[len(disk)-1].String(),
	})
	if err != nil {
		t.Fatalf("AnalyzeCellCluster() error = %v", err)
	}
	if result.Connected {
		t.Error("AnalyzeCellCluster().Connected = true, want false")
	}
	if len(result.ConnectedCells) != 3 {
		t.Errorf("len(ConnectedCells) = %d, want 3", len(result.ConnectedCells))
	}
	if len(result.DisconnectedCells) != 1 {
		t.Errorf("len(DisconnectedCells) = %d, want 1", len(result.DisconnectedCells))
	}
	if len(result.Components) != 2 {
		t.Errorf("len(Components) = %d, want 2", len(result.Components))
	}
}

func TestCellIDsFormOneClusterRejectsInvalidAndWrongResolution(t *testing.T) {
	if _, err := CellIDsFormOneCluster([]string{"not-a-cell"}); err == nil {
		t.Fatal("CellIDsFormOneCluster() error = nil, want invalid-cell error")
	}

	resolution7Cell, err := h3.LatLngToCell(h3.NewLatLng(37.7749, -122.4194), 7)
	if err != nil {
		t.Fatalf("create resolution-7 cell: %v", err)
	}
	if _, err := CellIDsFormOneCluster([]string{resolution7Cell.String()}); err == nil {
		t.Fatal("CellIDsFormOneCluster() error = nil, want wrong-resolution error")
	}
}

func TestGeoServiceClientAnalyzeRegion(t *testing.T) {
	origin, err := h3.LatLngToCell(h3.NewLatLng(37.7749, -122.4194), expectedResolution)
	if err != nil {
		t.Fatalf("create origin: %v", err)
	}
	disk, err := origin.GridDisk(3)
	if err != nil {
		t.Fatalf("create disk: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want := "/h3/cells/17220"; r.URL.Path != want {
			t.Errorf("request path = %q, want %q", r.URL.Path, want)
		}
		_ = json.NewEncoder(w).Encode(map[string][]string{
			"data": {disk[0].String(), disk[1].String(), disk[len(disk)-1].String()},
		})
	}))
	defer server.Close()

	client := NewGeoServiceClient(server.Client())
	client.BaseURL = server.URL
	result, err := client.AnalyzeRegion(context.Background(), 17220)
	if err != nil {
		t.Fatalf("AnalyzeRegion() error = %v", err)
	}
	if result.RegionID != 17220 {
		t.Errorf("RegionID = %d, want 17220", result.RegionID)
	}
	if result.Connected {
		t.Error("Connected = true, want false")
	}
	if got := len(result.ConnectedCells); got != 2 {
		t.Errorf("len(ConnectedCells) = %d, want 2", got)
	}
	if got := len(result.DisconnectedCells); got != 1 {
		t.Errorf("len(DisconnectedCells) = %d, want 1", got)
	}
}

func TestGeoServiceClientAnalyzeRegionHTTPError(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()

	client := NewGeoServiceClient(server.Client())
	client.BaseURL = server.URL
	_, err := client.AnalyzeRegion(context.Background(), int64(http.StatusNotFound))
	if err == nil {
		t.Fatal("AnalyzeRegion() error = nil, want HTTP error")
	}
	if !strings.Contains(err.Error(), strconv.Itoa(http.StatusNotFound)) {
		t.Errorf("AnalyzeRegion() error = %q, want status code", err)
	}
}
