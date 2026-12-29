//go:build integration

package opendota

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLiveAPI(t *testing.T) {
	ctx := context.Background()
	api := NewDefaultAPI()

	d, err := api.FetchMatchDetail(ctx, 271145478)
	require.NoError(t, err)
	assert.Equal(t, int64(271145478), d.MatchID)
	assert.NotEmpty(t, d.ReplayURL)

	_, err = api.FetchMatchDetail(ctx, 1)
	assert.ErrorIs(t, err, ErrMatchNotFound)

	pro, err := api.RecentPro(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, pro)
	assert.NotZero(t, pro[0].MatchID)
	t.Logf("%d pro matches, latest %+v", len(pro), pro[0])
}
