package httpapi

import (
	"net/http"

	openapi "github.com/nobbs/domestique/internal/httpapi/contract"
)

// The bounds on one request for borders: far more regions than a map shows, and
// a path longer than any published.
const (
	maximumBorderRegions = 100
	maximumRegionLength  = 200
)

// GetRegionBorders answers the outlines a map of the regions is drawn from.
func (h *Handler) GetRegionBorders(writer http.ResponseWriter, request *http.Request) {
	regions := request.URL.Query()["region"]
	if len(regions) == 0 || len(regions) > maximumBorderRegions {
		h.error(writer, http.StatusBadRequest, "invalid_request", "name 1 to 100 regions")

		return
	}
	for _, name := range regions {
		if len(name) > maximumRegionLength {
			h.error(writer, http.StatusBadRequest, "invalid_request", "a region is at most 200 characters")

			return
		}
	}
	borders, err := h.regionBorders(regions)
	if err != nil {
		logFailure(request, "reading the region borders failed", err)
		h.unavailable(writer)

		return
	}
	view := openapi.RegionBorders{Borders: make([]openapi.RegionBorder, len(borders))}
	for index, border := range borders {
		view.Borders[index] = openapi.RegionBorder{Region: border.Region, Polygons: border.Polygons}
	}
	h.writeJSON(writer, http.StatusOK, view)
}
