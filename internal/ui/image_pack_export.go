// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
)

const imagePackExportTimeout = 2 * time.Minute

func (a *App) exportRoomImagePack(roomID id.RoomID, pack matrix.RoomEmotePackStatus) {
	service := a.matrix
	if service == nil {
		return
	}
	name := sanitizeExportFilename(pack.Name, "sticker-pack") + ".zip"
	item := a.makeDownloadItem(roomID, name, "application/zip")
	item.ExportKey = "sticker-pack:" + string(roomID) + ":" + pack.StateKey
	a.runDownload(item, func(ctx context.Context, dir string, progress func(int64, int64)) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, imagePackExportTimeout)
		defer cancel()
		return service.DownloadRoomImagePack(ctx, roomID, pack.StateKey, name, dir, progress)
	})
}
