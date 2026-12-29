package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type readerFunc func(context.Context) (*Snapshot, error)

func (f readerFunc) Fetch(ctx context.Context) (*Snapshot, error) { return f(ctx) }

func TestFallbackReader_TriesSourcesInOrderEveryPoll(t *testing.T) {
	var calls []int
	first := readerFunc(func(context.Context) (*Snapshot, error) {
		calls = append(calls, 1)
		if len(calls) == 1 {
			return nil, errors.New("first validator unavailable")
		}
		return snapOf(11), nil
	})
	second := readerFunc(func(context.Context) (*Snapshot, error) {
		calls = append(calls, 2)
		return snapOf(10, b(a2, "u2", "n")), nil
	})
	third := readerFunc(func(context.Context) (*Snapshot, error) {
		t.Fatal("must stop at the first successful source")
		return nil, nil
	})
	r := &FallbackReader{sources: []Reader{first, second, third}, timeout: DefaultFetchTimeout}

	snap, err := r.Fetch(context.Background())
	require.NoError(t, err)
	require.Equal(t, a2, snap.Builders[0].Addr)
	snap, err = r.Fetch(context.Background())
	require.NoError(t, err)
	require.Empty(t, snap.Builders, "a valid empty snapshot is authoritative")
	require.Equal(t, []int{1, 2, 1}, calls, "each poll starts at the first configured source")
}
