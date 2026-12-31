package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/nobbs/domestique/internal/sqlite/internal/sqlcgen"
)

// placeNamesKept bounds the held names: many plans' worth of short strings,
// since one plan holds at most fifty waypoints.
const placeNamesKept = 4096

// PlaceName returns what the geocoder called coordinate, an opaque key. An
// empty name that was found is an answer: nothing there has a name.
func (s *Store) PlaceName(ctx context.Context, coordinate string) (name string, found bool, err error) {
	name, err = s.queries.GetPlaceName(ctx, coordinate)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("reading a place name: %w", err)
	}

	return name, true, nil
}

// StorePlaceName holds one name, dropping the oldest past placeNamesKept.
func (s *Store) StorePlaceName(ctx context.Context, coordinate, name string) error {
	return s.withTx(ctx, "place name", func(queries *sqlcgen.Queries) error {
		if err := queries.UpsertPlaceName(ctx, sqlcgen.UpsertPlaceNameParams{
			Coordinate: coordinate, Name: name,
		}); err != nil {
			return fmt.Errorf("storing a place name: %w", err)
		}
		if err := queries.PrunePlaceNames(ctx, placeNamesKept); err != nil {
			return fmt.Errorf("pruning place names: %w", err)
		}

		return nil
	})
}
