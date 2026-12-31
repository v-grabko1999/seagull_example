package contracts

// PlayRequest opens an fMP4 stream at the start of the sample video. The
// client closes its write side before reading.
type PlayRequest struct{ Member }

// PlayResponse reports the number of video bytes sent to the client.
type PlayResponse struct{ Bytes int }
