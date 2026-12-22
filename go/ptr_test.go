package eidos_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	eidos "github.com/marrolabs/eidos-sdk/go"
)

func TestPtr(t *testing.T) {
	p := eidos.Ptr(5)
	assert.Equal(t, 5, *p)
	s := eidos.Ptr("x")
	assert.Equal(t, "x", *s)
	z := eidos.Ptr(false)
	require.NotNil(t, z)
	assert.False(t, *z)
	// each call returns a fresh pointer
	a, b := eidos.Ptr(1), eidos.Ptr(1)
	assert.NotSame(t, a, b)
	*a = 2
	assert.Equal(t, 1, *b)
}
