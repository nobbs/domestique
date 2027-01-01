package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/nobbs/domestique/internal/rider"
	"github.com/nobbs/domestique/internal/sqlite/internal/sqlcgen"
)

// RiderProfile reads one subject's own parameters. A subject who has entered
// nothing has an empty profile rather than a missing one: there is no state to
// distinguish, and every field is optional anyway.
func (s *Store) RiderProfile(ctx context.Context, subject string) (rider.Profile, error) {
	row, err := s.queries.GetRiderProfile(ctx, subject)
	if errors.Is(err, sql.ErrNoRows) {
		return rider.Profile{}, nil
	}
	if err != nil {
		return rider.Profile{}, fmt.Errorf("reading the rider profile: %w", err)
	}

	return rider.Profile{
		MaxHeartRateBPM:               riderValue(row.MaxHeartRateBpm),
		RestingHeartRateBPM:           riderValue(row.RestingHeartRateBpm),
		ThresholdHeartRateBPM:         riderValue(row.ThresholdHeartRateBpm),
		FunctionalThresholdPowerWatts: riderValue(row.FunctionalThresholdPowerWatts),
		RiderMassKG:                   riderValue(row.RiderMassKg),
		BikeMassKG:                    riderValue(row.BikeMassKg),
		DragAreaM2:                    riderValue(row.DragAreaM2),
		RollingResistance:             riderValue(row.RollingResistance),
	}, nil
}

// SetRiderProfile replaces one subject's parameters whole, the way every
// settings section is replaced whole.
//
//nolint:gocritic // value param: a profile is eight optional numbers, copied as cheaply as a pointer.
func (s *Store) SetRiderProfile(ctx context.Context, subject string, profile rider.Profile) error {
	if err := s.queries.UpsertRiderProfile(ctx, sqlcgen.UpsertRiderProfileParams{
		Subject:                       subject,
		MaxHeartRateBpm:               nullRiderValue(profile.MaxHeartRateBPM),
		RestingHeartRateBpm:           nullRiderValue(profile.RestingHeartRateBPM),
		ThresholdHeartRateBpm:         nullRiderValue(profile.ThresholdHeartRateBPM),
		FunctionalThresholdPowerWatts: nullRiderValue(profile.FunctionalThresholdPowerWatts),
		RiderMassKg:                   nullRiderValue(profile.RiderMassKG),
		BikeMassKg:                    nullRiderValue(profile.BikeMassKG),
		DragAreaM2:                    nullRiderValue(profile.DragAreaM2),
		RollingResistance:             nullRiderValue(profile.RollingResistance),
		UpdatedAtUnix:                 time.Now().Unix(),
	}); err != nil {
		return fmt.Errorf("storing the rider profile: %w", err)
	}

	return nil
}

// riderCredentialAD is the associated data a rider credential is sealed
// under: the subject and the name together, so a ciphertext moved between
// riders or between names fails to open rather than decrypting as something
// it never was.
func riderCredentialAD(subject string, name rider.CredentialName) string {
	return "rider/" + subject + "/" + string(name)
}

// RiderCredentials reads every credential a subject has entered. A name never
// stored is absent from the map rather than an unset value in it.
func (s *Store) RiderCredentials(ctx context.Context, subject string) (map[rider.CredentialName]rider.Credential, error) {
	rows, err := s.queries.ListRiderCredentials(ctx, subject)
	if err != nil {
		return nil, fmt.Errorf("reading the rider credentials: %w", err)
	}
	credentials := make(map[rider.CredentialName]rider.Credential, len(rows))
	for _, row := range rows {
		name := rider.CredentialName(row.Name)
		value, decryptErr := s.decrypt(riderCredentialAD(subject, name), row.Value)
		if decryptErr != nil {
			return nil, fmt.Errorf("reading a rider credential: %w", decryptErr)
		}
		credentials[name] = rider.NewCredential(value)
	}

	return credentials, nil
}

// SetRiderCredentials writes only the names it is given, so a settings page
// can offer a replacement without ever having been told the current value. A
// credential carrying no bytes is removed, the same rule writeRuntimeSecrets
// follows for a deployment credential.
func (s *Store) SetRiderCredentials(
	ctx context.Context, subject string, credentials map[rider.CredentialName]rider.Credential,
) error {
	return s.withTx(ctx, "rider credentials", func(queries *sqlcgen.Queries) error {
		for name, credential := range credentials {
			// The stored Zwift FTP was read with the account these name; any change
			// to them makes it no longer this rider's to show.
			if name == rider.CredentialZwiftEmail || name == rider.CredentialZwiftPassword {
				if err := queries.DeleteRiderZwiftFTP(ctx, subject); err != nil {
					return fmt.Errorf("clearing the rider's zwift ftp: %w", err)
				}
			}
			if !credential.IsSet() {
				if err := queries.DeleteRiderCredential(ctx, sqlcgen.DeleteRiderCredentialParams{
					Subject: subject, Name: string(name),
				}); err != nil {
					return fmt.Errorf("clearing a rider credential: %w", err)
				}
				continue
			}
			ciphertext, encryptErr := s.encrypt(riderCredentialAD(subject, name), credential.Bytes())
			if encryptErr != nil {
				return fmt.Errorf("encrypting a rider credential: %w", encryptErr)
			}
			if err := queries.UpsertRiderCredential(ctx, sqlcgen.UpsertRiderCredentialParams{
				Subject: subject, Name: string(name), Value: ciphertext, UpdatedAtUnix: time.Now().Unix(),
			}); err != nil {
				return fmt.Errorf("storing a rider credential: %w", err)
			}
		}

		return nil
	})
}

// RiderSuggestions reads the best efforts the given targets' recent rides hold,
// as the numbers those efforts imply. The best is the best across all of them,
// so a rider with a second connected account is offered their better effort.
// Rides that carry no such sensor yield no suggestion, which is what lets the
// page offer one field a figure and not the next.
func (s *Store) RiderSuggestions(
	ctx context.Context, targetIDs []string, workoutTypeIDs []int, since time.Time,
) (rider.Suggestions, error) {
	// sqlc expands the slice into the IN list, and an empty one would expand to
	// `IN ()`, which is not SQL. A caller with no target has nothing to read anyway.
	if len(targetIDs) == 0 {
		return rider.Suggestions{}, nil
	}
	stopping, err := s.riderStopping(ctx, targetIDs, workoutTypeIDs, since)
	if err != nil {
		return rider.Suggestions{}, err
	}
	efforts, err := s.bestEfforts(ctx, targetIDs, since)
	if err != nil {
		return rider.Suggestions{}, err
	}
	suggestions := foldBestEfforts(efforts)
	if !suggestions.FunctionalThresholdPowerWatts.Set {
		// Also when the window held power but no estimate, a ride too short for
		// one: an older, dated estimate says more than none.
		older, olderErr := s.bestEfforts(
			ctx, targetIDs, since.Add(rider.SuggestionWindow-rider.FunctionalThresholdPowerFallbackWindow),
		)
		if olderErr != nil {
			return rider.Suggestions{}, olderErr
		}
		fallback := foldBestEfforts(older)
		suggestions.FunctionalThresholdPowerWatts = fallback.FunctionalThresholdPowerWatts
		suggestions.FunctionalThresholdPowerFrom = fallback.FunctionalThresholdPowerFrom
	}
	suggestions.Stopping = stopping

	return suggestions, nil
}

// riderStopping reads the habit off the summaries of the rider's own rides of
// an eligible type. No eligible type is no corpus rather than every type.
func (s *Store) riderStopping(
	ctx context.Context, targetIDs []string, workoutTypeIDs []int, since time.Time,
) (rider.Stopping, error) {
	if len(workoutTypeIDs) == 0 {
		return rider.Stopping{}, nil
	}
	types := make([]int64, len(workoutTypeIDs))
	for index, id := range workoutTypeIDs {
		types[index] = int64(id)
	}
	rows, err := s.queries.ListRiderStoppingRides(ctx, sqlcgen.ListRiderStoppingRidesParams{
		SinceUnix:      since.Unix(),
		TargetSlots:    targetIDs,
		WorkoutTypeIds: types,
	})
	if err != nil {
		return rider.Stopping{}, fmt.Errorf("reading the recorded ride summaries: %w", err)
	}
	rides := make([]rider.StoppingRide, 0, len(rows))
	for _, row := range rows {
		rides = append(rides, rider.StoppingRide{
			DistanceMetres: row.DistanceMetres,
			MovingSeconds:  row.MovingSeconds,
			ElapsedSeconds: row.ElapsedSeconds,
		})
	}

	return rider.MeasureStopping(rides), nil
}

func riderValue(value sql.NullFloat64) rider.Value {
	if !value.Valid {
		return rider.Value{}
	}

	return rider.Set(value.Float64)
}

func nullRiderValue(value rider.Value) sql.NullFloat64 {
	return sql.NullFloat64{Float64: value.Number, Valid: value.Set}
}

// RiderZwiftCredentials are one rider's own Zwift email and password, each
// empty when they have not entered it.
func (s *Store) RiderZwiftCredentials(ctx context.Context, subject string) (email, password []byte, err error) {
	credentials, err := s.RiderCredentials(ctx, subject)
	if err != nil {
		return nil, nil, err
	}

	return credentials[rider.CredentialZwiftEmail].Bytes(), credentials[rider.CredentialZwiftPassword].Bytes(), nil
}

// SetRiderZwiftFTP records the FTP a Zwift poll's sign-in read from the
// rider's own profile, and when it was read, unless the rider no longer holds
// both Zwift credentials. Zero or less removes it.
func (s *Store) SetRiderZwiftFTP(ctx context.Context, subject string, watts float64, at time.Time) error {
	if watts <= 0 {
		if err := s.queries.DeleteRiderZwiftFTP(ctx, subject); err != nil {
			return fmt.Errorf("clearing the rider's zwift ftp: %w", err)
		}

		return nil
	}
	if err := s.queries.UpsertRiderZwiftFTP(ctx, sqlcgen.UpsertRiderZwiftFTPParams{
		Subject: subject, FtpWatts: watts, ReadAtUnix: at.Unix(),
	}); err != nil {
		return fmt.Errorf("storing the rider's zwift ftp: %w", err)
	}

	return nil
}

// RiderZwiftFTP reads the FTP the last Zwift poll found, and when it read it.
// Unset when the rider has never connected Zwift or Zwift sent none.
func (s *Store) RiderZwiftFTP(ctx context.Context, subject string) (rider.Value, time.Time, error) {
	row, err := s.queries.GetRiderZwiftFTP(ctx, subject)
	if errors.Is(err, sql.ErrNoRows) {
		return rider.Value{}, time.Time{}, nil
	}
	if err != nil {
		return rider.Value{}, time.Time{}, fmt.Errorf("reading the rider's zwift ftp: %w", err)
	}

	return rider.Set(row.FtpWatts), time.Unix(row.ReadAtUnix, 0).UTC(), nil
}

// HoldsIndoorAccount reports whether a rider has entered both the email and the
// password of a Zwift or a MyWhoosh account.
func (s *Store) HoldsIndoorAccount(ctx context.Context, subject string) (bool, error) {
	credentials, err := s.RiderCredentials(ctx, subject)
	if err != nil {
		return false, err
	}

	return rider.HasMyWhooshPair(credentials) ||
		credentials[rider.CredentialZwiftEmail].IsSet() && credentials[rider.CredentialZwiftPassword].IsSet(), nil
}
