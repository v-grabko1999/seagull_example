package contracts

// ChatExportRequest streams shared-room history as JSON Lines. The client
// closes its write side before reading the transcript.
type ChatExportRequest struct{ Member }

// ChatExportResponse reports the number of records written to the stream.
type ChatExportResponse struct{ Count int }
