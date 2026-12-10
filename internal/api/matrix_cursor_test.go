package api

import (
	"encoding/base64"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
)

const (
	cursorMatrixID = "0193b1d0-6f4e-7c2a-9b31-123456789abc"
	cursorDate     = "2026-12-07T08:27:52.123456789Z"
)

func matrixCursorJSON() string {
	return fmt.Sprintf(`{"v":1,"f":%q,"k":%q,"i":%q}`, matrixCursorFilter, cursorDate, cursorMatrixID)
}

func TestMatrixCursorRoundTrip(t *testing.T) {
	position := catalog.Position{
		CreatedAt: time.Date(2026, 12, 7, 11, 27, 52, 123456789, time.FixedZone("UTC+3", 3*60*60)),
		MatrixID:  uuid.MustParse(cursorMatrixID),
	}

	cursor, err := encodeMatrixCursor(position)
	require.NoError(t, err)
	require.Equal(t, base64.RawURLEncoding.EncodeToString([]byte(matrixCursorJSON())), cursor)

	decoded, err := decodeMatrixCursor(cursor)
	require.NoError(t, err)
	require.Equal(t, position.MatrixID, decoded.MatrixID)
	require.Equal(t, position.CreatedAt.UTC(), decoded.CreatedAt)
	require.Equal(t, position.CreatedAt.Nanosecond(), decoded.CreatedAt.Nanosecond())
}

func TestDecodeMatrixCursorRejectsMalformedBase64(t *testing.T) {
	valid := base64.RawURLEncoding.EncodeToString([]byte(matrixCursorJSON()))
	for _, test := range []struct {
		name   string
		cursor string
	}{
		{name: "empty", cursor: ""},
		{name: "invalid alphabet", cursor: "a+//"},
		{name: "padding", cursor: valid + "="},
		{name: "line break", cursor: valid[:4] + "\n" + valid[4:]},
	} {
		t.Run(test.name, func(t *testing.T) {
			position, err := decodeMatrixCursor(test.cursor)
			require.ErrorIs(t, err, errInvalidCursor)
			require.Equal(t, catalog.Position{}, position)
		})
	}
}

func TestDecodeMatrixCursorRejectsInvalidPayload(t *testing.T) {
	prefix := fmt.Sprintf(`{"v":1,"f":%q,`, matrixCursorFilter)
	valid := matrixCursorJSON()
	for _, test := range []struct {
		name    string
		payload string
	}{
		{name: "invalid JSON", payload: prefix + `"k":`},
		{name: "trailing JSON", payload: valid + `{}`},
		{name: "missing date", payload: prefix + `"i":"` + cursorMatrixID + `"}`},
		{name: "missing matrix ID", payload: prefix + `"k":"` + cursorDate + `"}`},
		{name: "null date", payload: prefix + `"k":null,"i":"` + cursorMatrixID + `"}`},
		{name: "null matrix ID", payload: prefix + `"k":"` + cursorDate + `","i":null}`},
		{name: "invalid UUID", payload: prefix + `"k":"` + cursorDate + `","i":"invalid"}`},
		{name: "nil UUID", payload: prefix + `"k":"` + cursorDate + `","i":"00000000-0000-0000-0000-000000000000"}`},
		{name: "invalid date", payload: prefix + `"k":"2026-02-29T08:27:52Z","i":"` + cursorMatrixID + `"}`},
		{name: "excess time precision", payload: prefix + `"k":"2026-12-07T08:27:52.1234567891Z","i":"` + cursorMatrixID + `"}`},
		{name: "duplicate matrix ID", payload: prefix + `"k":"` + cursorDate + `","i":"0193b1d0-6f4e-7c2a-9b31-123456789abd","i":"` + cursorMatrixID + `"}`},
		{name: "unknown field", payload: valid[:len(valid)-1] + `,"extra":"backend"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			cursor := base64.RawURLEncoding.EncodeToString([]byte(test.payload))
			position, err := decodeMatrixCursor(cursor)
			require.ErrorIs(t, err, errInvalidCursor)
			require.Equal(t, catalog.Position{}, position)
		})
	}
}

func TestMatrixCursorRejectsDictionaryCursor(t *testing.T) {
	cursor := encodeCursor(filterFingerprint("skills"), cursorDate, uuid.MustParse(cursorMatrixID))
	_, err := decodeMatrixCursor(cursor)
	require.ErrorIs(t, err, errInvalidCursor)
}

func TestEncodeMatrixCursorRejectsIncompletePosition(t *testing.T) {
	for _, position := range []catalog.Position{
		{MatrixID: uuid.MustParse(cursorMatrixID)},
		{CreatedAt: time.Unix(1, 0).UTC()},
	} {
		cursor, err := encodeMatrixCursor(position)
		require.ErrorIs(t, err, errInvalidCursor)
		require.Empty(t, cursor)
	}
}
