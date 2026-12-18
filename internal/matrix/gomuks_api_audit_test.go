// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"reflect"
	"strings"
	"testing"

	"crychic/internal/hicli"
)

func TestGomuksAPIAudit(t *testing.T) {
	t.Parallel()
	// JSONAPI embeds *HiClient. Count promoted methods called directly on
	// HiClient as used, but distinguish JSON wrappers that shadow them.
	const (
		used    = "used"
		skipped = "skipped"
	)
	audit := map[string]struct{ status, note string }{
		"ArchiveLeftRoom":                   {used, "details.go"},
		"CalculateRoomID":                   {skipped, "Room creation uses the server-assigned ID"},
		"CancelSend":                        {used, "client_send.go"},
		"CheckServerVersions":               {used, "capabilities.go"},
		"ClearUnverifiedNextBatch":          {used, "verification_finish.go"},
		"CompleteGuestRegister":             {used, "auth_register.go"},
		"CompleteGuestUpgrade":              {used, "auth_register.go"},
		"CompleteRegister":                  {used, "auth_register.go"},
		"ConvertToDM":                       {skipped, "DM conversion runs inside hicli command handlers"},
		"CreateAlias":                       {used, "room_settings.go"},
		"CreateRoom":                        {used, "room_create.go and details.go"},
		"DeleteAlias":                       {used, "room_settings.go"},
		"DiscardOutboundGroupSession":       {used, "commands.go"},
		"DiscoverHomeserver":                {skipped, "client_session2.go uses mautrix discovery before login"},
		"Encrypt":                           {used, "scheduled.go"},
		"EncryptAccountTokens":              {used, "client.go"},
		"EnsureGroupSessionShared":          {skipped, "hicli manages session sharing on send"},
		"FetchKeysForOutdatedUsers":         {skipped, "Key refresh belongs to hicli's background queue"},
		"ForgetRoom":                        {used, "left.go"},
		"GenerateRecoveryKey":               {skipped, "encryption_reset.go owns recovery key creation and confirmation"},
		"GetCapabilities":                   {skipped, "capabilities.go combines mautrix capabilities and versions"},
		"GetCatchupSync":                    {skipped, "In-process events need no reconnect catch-up payload"},
		"GetCommandDefinitions":             {skipped, "bot_commands.go reads room bot definitions from state"},
		"GetDMUserID":                       {skipped, "DM targets come from synced room metadata"},
		"GetEvent":                          {skipped, "events.go uses HiClient.GetEvent directly"},
		"GetEventByRowID":                   {skipped, "Local row lookups use the event database"},
		"GetEventContext":                   {skipped, "focused.go uses HiClient.GetEventContext directly"},
		"GetInitialSync":                    {used, "client_session.go"},
		"GetLocalAliases":                   {skipped, "Room alias settings use canonical alias state"},
		"GetLoginFlows":                     {used, "auth.go"},
		"GetMediaConfig":                    {skipped, "capabilities.go queries mautrix for upload limits"},
		"GetServerNotifications":            {used, "client_search.go"},
		"GetMentions":                       {skipped, "client_search.go calls HiClient.GetMentions directly"},
		"GetMutualRooms":                    {skipped, "mutual_rooms.go calls HiClient.GetMutualRooms with a page budget"},
		"GetOwnDevices":                     {used, "account.go"},
		"GetProfile":                        {used, "directory.go and profile.go"},
		"GetProfileEncryptionInfo":          {used, "account.go"},
		"GetRTCTransports":                  {used, "rtc_transport.go"},
		"GetReceipts":                       {skipped, "Receipt state comes from sync and local storage"},
		"GetRelatedEvents":                  {skipped, "poll.go and thread_view.go query relations locally"},
		"GetRoomDirectory":                  {skipped, "directory.go supports null room type filters"},
		"GetRoomState":                      {skipped, "client_paginate.go calls HiClient.GetRoomState directly"},
		"GetRoomSummary":                    {skipped, "client_space.go passes via servers to mautrix"},
		"GetRoomVisibility":                 {used, "room_settings.go"},
		"GetSpaceHierarchy":                 {skipped, "client_space.go pages through mautrix.Hierarchy"},
		"GetSpecificRoomState":              {skipped, "State lookups use CurrentState or mautrix.StateEvent"},
		"GetState":                          {skipped, "auth.go calls HiClient.State directly"},
		"GetStoredSecret":                   {used, "verification_finish.go"},
		"GetStickyEvents":                   {skipped, "Sticky event updates arrive via sync"},
		"GetThreads":                        {used, "thread_list.go"},
		"GetTurnServers":                    {skipped, "No WebRTC calls"},
		"GetUnredactedEvent":                {skipped, "Timeline respects redactions"},
		"GetVersions":                       {skipped, "capabilities.go uses cached server versions"},
		"HasLoadedPrivateKeys":              {used, "client_session.go"},
		"HasLocalVerificationSecrets":       {used, "verification_finish.go"},
		"ImportVerificationSecrets":         {used, "verification_finish.go"},
		"IsAwaitingVerificationSecrets":     {used, "verification_finish.go"},
		"IsGuest":                           {used, "auth_register.go"},
		"IsLoggedIn":                        {used, "client_session.go"},
		"IsSyncing":                         {used, "netstatus.go"},
		"JoinRoom":                          {used, "invites.go, details.go, and emotes.go"},
		"KnockRoom":                         {skipped, "knock.go passes join parameters directly to mautrix"},
		"LeaveRoom":                         {used, "details.go"},
		"ListenToDevice":                    {skipped, "No separate JSON to-device subscriber"},
		"Load":                              {used, "client_session.go"},
		"LoadPushRules":                     {used, "account_notify.go"},
		"LocalRecoverySecrets":              {used, "recovery.go"},
		"Login":                             {skipped, "client_session2.go uses HiClient.LoginPassword"},
		"LoginAndVerify":                    {skipped, "Login and verification are separate steps"},
		"LoginCustom":                       {used, "auth.go"},
		"LoginPassword":                     {used, "client_session2.go"},
		"Logout":                            {skipped, "client_session2.go handles token revocation and local cleanup"},
		"MarkAwaitingSecrets":               {used, "verification_finish.go"},
		"MarkHasRecoveryKey":                {used, "recovery.go"},
		"MarkPresenceUnsupported":           {used, "client_presence.go"},
		"MarkRead":                          {skipped, "unread.go calls HiClient.MarkRead directly"},
		"MarkRoomReadState":                 {used, "space_read.go"},
		"MuteRoom":                          {skipped, "Room notification levels are managed via push rules"},
		"OAuthExchangeToken":                {used, "auth.go"},
		"OAuthGenerateDeviceCode":           {used, "auth_devicecode.go"},
		"OAuthGetAuthorizationURL":          {used, "auth.go"},
		"OAuthPollDeviceCode":               {used, "auth_devicecode.go"},
		"OAuthRegisterClient":               {used, "auth.go and auth_devicecode.go"},
		"OAuthSimpleDeviceCode":             {skipped, "auth_devicecode.go separates code generation and polling"},
		"OwnCrossSigningPublicKeys":         {used, "verification_finish.go"},
		"Paginate":                          {skipped, "client_paginate.go uses HiClient.Paginate directly"},
		"PaginateCached":                    {used, "client_paginate.go"},
		"PaginateManual":                    {skipped, "focused.go calls HiClient.PaginateManual directly"},
		"PaginateServer":                    {used, "history_search.go"},
		"PauseSync":                         {used, "client_session.go and client_session2.go"},
		"PollToDeviceEvents":                {used, "verification.go"},
		"PreloadStoredCrossSigningSecrets":  {used, "verification_finish.go"},
		"PresenceRetryAfter":                {used, "presence.go"},
		"PresenceUnsupported":               {used, "client_presence.go"},
		"ProcessCommand":                    {skipped, "commands.go routes local commands via HiClient.SendMessage"},
		"PublishPresence":                   {used, "presence.go"},
		"PublishRoom":                       {used, "room_settings.go"},
		"PurgeLeftRoom":                     {used, "left.go and details.go"},
		"PutStoredSecret":                   {used, "verification_finish.go"},
		"RTCLivekitDelegateDelayedLeave":    {used, "rtc_transport.go"},
		"RTCTransports":                     {skipped, "GetRTCTransports is the JSON wrapper around it"},
		"RTCLivekitGetToken":                {used, "rtc_transport.go"},
		"RecordLocalReceipt":                {used, "space_read.go"},
		"RedactEvent":                       {skipped, "client_send.go uses mautrix redaction directly"},
		"Relogin":                           {used, "relogin.go"},
		"ReloginClient":                     {used, "relogin.go"},
		"ReloginLoginToken":                 {used, "relogin.go"},
		"ReloginPassword":                   {used, "relogin.go"},
		"RegisterHomeserverPush":            {skipped, "Desktop notifications use the running sync session"},
		"RegisterPush":                      {skipped, "No external push gateway"},
		"ReportEvent":                       {skipped, "report.go handles server reporting directly"},
		"ReprocessExistingEvent":            {skipped, "hicli owns event processing and decryption retries"},
		"RequestOpenIDToken":                {used, "identity_server.go"},
		"RequestQueuedSessions":             {skipped, "hicli drains session requests in the background"},
		"RequestSecret":                     {used, "verification_finish.go"},
		"RerequestSession":                  {used, "room_keys.go"},
		"Resend":                            {used, "client_send.go"},
		"ResendEvent":                       {skipped, "client_send.go uses HiClient.Resend by transaction ID"},
		"ResetEncryption":                   {skipped, "encryption_reset.go orchestrates recovery and reset"},
		"ResetMasterKeyTOFU":                {used, "account.go"},
		"ResetNetworkConnections":           {used, "netstatus.go"},
		"ResolveAlias":                      {skipped, "The join endpoint accepts aliases directly"},
		"RestoreKeyBackup":                  {skipped, "Missing keys are fetched on demand by hicli"},
		"RestoreSlidingCursors":             {used, "client_session.go"},
		"ResumeSync":                        {skipped, "No explicit sync pause"},
		"RotateSharedOutboundGroupSessions": {used, "sender_trust.go"},
		"RunRequestQueue":                   {skipped, "HiClient starts its own request worker"},
		"SSSSMachine":                       {used, "recovery.go"},
		"SearchLocal":                       {skipped, "Local search uses Crychic's own queries"},
		"SearchServer":                      {used, "client_search.go"},
		"Send":                              {used, "client_send.go"},
		"SendEvent":                         {skipped, "client_send.go calls HiClient.Send directly"},
		"SendMessage":                       {skipped, "client_send.go passes typed message content to HiClient.SendMessage"},
		"SendMessageAndWait":                {used, "client_send.go waits for the homeserver to accept an edit"},
		"SendRawMessageAndWait":             {used, "edit_media.go sends raw media caption edits"},
		"SendStickyEvent":                   {used, "sticky_send.go"},
		"SendToDevice":                      {skipped, "Verification and crypto own to-device messages"},
		"SetAccountData":                    {skipped, "account_data.go sends typed data via mautrix"},
		"SetKeyBackupUploadEnabled":         {used, "key_backup_pref.go"},
		"SetMembership":                     {used, "moderation.go"},
		"SetProfileField":                   {used, "profile.go (m.tz and biography)"},
		"SetSecretPushReceiver":             {used, "verification.go"},
		"SetSendKeysTrust":                  {used, "sender_trust.go"},
		"SetSlidingSubscriptions":           {used, "runtime.go"},
		"SetState":                          {skipped, "commands.go passes typed state to HiClient.SetState"},
		"SetTyping":                         {skipped, "client_typing_search.go calls HiClient.SetTyping directly"},
		"ShouldSendInitPayload":             {skipped, "client_session.go loads initial sync explicitly"},
		"SignOwnDevice":                     {used, "verification_finish.go"},
		"SlidingProgress":                   {used, "runtime.go"},
		"Start":                             {used, "client_session2.go"},
		"State":                             {used, "auth.go"},
		"Stop":                              {used, "client_session.go"},
		"SubmitJSONCommand":                 {skipped, "In-process calls need no JSON transport"},
		"Sync":                              {used, "netstatus.go"},
		"SyncToDeviceQueue":                 {skipped, "To-device delivery is managed by hicli sync"},
		"TrackUserDevices":                  {skipped, "account.go reads cached encryption information without starting device tracking"},
		"UpdateDelayedEvent":                {skipped, "scheduled.go selects the server's delayed events API"},
		"UpdatePushRule":                    {skipped, "Notification settings write push rules directly"},
		"UpgradeDatabases":                  {used, "client.go and client_session.go"},
		"UpgradeRoom":                       {used, "room_settings.go"},
		"UsesSlidingSync":                   {used, "presence.go"},
		"Verify":                            {skipped, "client_session2.go uses HiClient.Verify directly"},
		"WaitForEventDecryption":            {skipped, "Timeline updates asynchronously on EventsDecrypted"},
		"WakeupRequestQueue":                {skipped, "Queue owners wake their own worker"},
	}

	api := reflect.TypeOf((*hicli.JSONAPI)(nil))
	for i := range api.NumMethod() {
		name := api.Method(i).Name
		if _, ok := audit[name]; !ok {
			t.Errorf("unaudited hicli.JSONAPI method: %s", name)
		}
	}
	for name, entry := range audit {
		if _, ok := api.MethodByName(name); !ok {
			t.Errorf("stale hicli.JSONAPI audit entry: %s", name)
		}
		if (entry.status != used && entry.status != skipped) || strings.TrimSpace(entry.note) == "" {
			t.Errorf("%s needs a usage location or reason for skipping", name)
		}
	}
}
