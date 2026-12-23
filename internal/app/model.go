package app

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"bmp/internal/musiccache"
	"bmp/internal/musicstore"
	"bmp/internal/playback"
	"bmp/internal/serverapi"
	"bmp/internal/settings"
	"bmp/internal/spectrum"
	"bmp/internal/theme"
	"bmp/internal/ui"
	"bmp/internal/update"
	"bmp/internal/youtubemusic"
)

type tickMsg time.Time
type spectrumTickMsg time.Time

type youtubeMusicLibraryMsg struct {
	client    *youtubemusic.Client
	account   youtubemusic.Account
	playlists []youtubemusic.Playlist
	err       error
	// saved marks the copy saved when the library was last read, shown
	// while BMP signs in.
	saved bool
}

type youtubeMusicPlaylistMsg struct {
	playlist youtubemusic.Playlist
	// serverEdits are the playlist's edits on the BMP server, if any.
	serverEdits *musicstore.Edits
	err         error
	// saved marks the copy saved when the playlist was last read, and
	// refresh the playlist read again behind it.
	saved, refresh bool
}

type youtubeMusicPlaybackMsg struct {
	generation int
	player     playback.Player
	trackIndex int
	videoID    string
	err        error
}

type youtubeMusicControlMsg struct {
	snapshot playback.Snapshot
	err      error
}

type updateCheckMsg struct{}

type updatedMsg struct {
	tag    string
	err    error
	manual bool
}

// installUpdate installs a newer release in the background. Failures, such as
// being offline, wait for the next check. manual is a check asked for from the
// command palette.
func installUpdate(parent context.Context, manual bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
		defer cancel()
		tag, err := update.Install(ctx)
		if err != nil {
			log.Printf("update check failed: %v", err)
		} else if tag != "" {
			log.Printf("installed %s", tag)
		}
		return updatedMsg{tag: tag, err: err, manual: manual}
	}
}

type youtubeMusicView int

const (
	youtubeMusicLibraryView youtubeMusicView = iota
	youtubeMusicPlaylistView
)

type youtubeMusicDeleteTarget int

const (
	youtubeMusicDeleteNone youtubeMusicDeleteTarget = iota
	youtubeMusicDeleteTrack
)

const (
	playlistScroll = "playlists"
	trackScroll    = "tracks"
)

type settingsSavedMsg struct {
	generation int
	savedAt    time.Time
	err        error
}

type Model struct {
	appContext                   context.Context
	appCancel                    context.CancelFunc
	width                        int
	height                       int
	terminalTitle                string
	paletteOpen                  bool
	paletteSelected              int
	setupOpen                    bool
	setupStep                    setupStep
	setupSelected                int
	setupChecking                bool
	setupStatus                  string
	setupStatusError             bool
	setupBrowser                 string
	setupFolder                  textinput.Model
	now                          time.Time
	colors                       theme.Theme
	listScroll                   map[string]int
	listRows                     map[string]int
	youtubeMusicClient           *youtubemusic.Client
	youtubeMusicAccount          youtubemusic.Account
	youtubeMusicPlaylists        []youtubemusic.Playlist
	youtubeMusicPlaylistSelected int
	youtubeMusicPlaylist         youtubemusic.Playlist
	// youtubeMusicQueue is the playlist playback runs from. The playing, loop,
	// pending and shuffle-history positions index it, not the open playlist.
	youtubeMusicQueue youtubemusic.Playlist
	// youtubeMusicQueueStale is set by Ctrl+R so the queue's playlist is read
	// again when it opens, instead of reopening as it plays.
	youtubeMusicQueueStale     bool
	youtubeMusicShuffleHistory []int
	youtubeMusicShuffleBack    bool
	// youtubeMusicEdits are the open playlist's edits made in BMP.
	youtubeMusicEdits             musicstore.Edits
	youtubeMusicTrackSelected     int
	youtubeMusicView              youtubeMusicView
	youtubeMusicNaming            bool
	youtubeMusicNameInput         textinput.Model
	youtubeMusicPicking           bool
	youtubeMusicPickTracks        []youtubemusic.Track
	youtubeMusicPicked            []bool
	youtubeMusicPickSelected      int
	youtubeMusicSyncs             []playlistSync
	youtubeMusicSyncing           bool
	youtubeMusicEntryIDs          map[string]string
	youtubeMusicSearchOpen        bool
	youtubeMusicSearchAdding      bool
	youtubeMusicSearchInput       textinput.Model
	youtubeMusicSearchResults     []youtubemusic.Track
	youtubeMusicSearchSelected    int
	youtubeMusicSearchGeneration  int
	youtubeMusicSearchLoading     bool
	youtubeMusicSearchErr         error
	youtubeMusicSearchLocal       []musiccache.LocalTrack
	youtubeMusicURLResolving      bool
	youtubeMusicDeletePending     youtubeMusicDeleteTarget
	youtubeMusicDeleteStatus      string
	youtubeMusicDeleteStatusError bool
	youtubeMusicLoading           bool
	youtubeMusicSigningIn         bool
	youtubeMusicErr               error
	youtubeMusicPlayer            playback.Player
	youtubeMusicPlayback          playback.Snapshot
	youtubeMusicPlaybackErr       error
	youtubeMusicResolving         bool
	youtubeMusicPlayingIndex      int
	youtubeMusicPlayingVideoID    string
	youtubeMusicPlayGeneration    int
	youtubeMusicLoopTrackIndex    int
	youtubeMusicShuffle           bool
	youtubeMusicCache             *musiccache.Cache
	youtubeMusicCacheErr          error
	youtubeMusicCached            map[string]string
	youtubeMusicCacheEvents       <-chan youtubeMusicCacheEvent
	youtubeMusicCacheCancel       context.CancelFunc
	youtubeMusicCacheGeneration   int
	youtubeMusicCacheStatus       youtubeMusicCacheEvent
	youtubeMusicPendingIndex      int
	youtubeMusicDownloadIndex     int
	youtubeMusicNextIndex         int
	youtubeMusicFailed            map[int]bool
	youtubeMusicSkipDownload      map[string]bool
	youtubeMusicCacheStatusNow    bool
	youtubeMusicCacheSize         int64
	youtubeMusicStore             *musicstore.Store
	youtubeMusicStoreErr          error
	youtubeMusicPlayCounts        map[string]uint64
	spectrumAnalyzer              *spectrum.Analyzer
	coverURL                      string
	coverImageURL                 string
	coverImage                    image.Image
	coverRender                   *coverRender
	spectrumTicking               bool
	snowTicks                     int
	persistedSettings             settings.State
	settingsErr                   error
	settingsDirty                 bool
	settingsSaving                bool
	settingsLastSaved             time.Time
	settingsGeneration            int
	musicRestorePending           bool
	musicRestoreTrackIndex        int
	musicRestorePosition          time.Duration
	musicRestorePaused            bool

	// updateTag is the release installed for the next run, updateStatus the
	// result of a check from the command palette, and restart asks main to
	// start the installed release once BMP closes.
	updateTag      string
	updateStatus   string
	updateChecking bool
	restart        bool

	// The BMP server the music is shared through, nil without one.
	server            *serverapi.Client
	serverSongs       map[string]string
	serverLibrary     []youtubemusic.Playlist
	serverSyncing     bool
	serverUploading   bool
	serverUploadAgain bool
	serverErr         error
	serverSetupOpen   bool
	serverInputs      [3]textinput.Model
	serverFocus       int
	serverChecking    bool
	serverSetupStatus string
	serverSetupError  bool
	// The background download filling the music folder for the server.
	backgroundCancel     context.CancelFunc
	backgroundGeneration int
	backgroundSkip       map[string]bool
}

var themeCommands = []theme.Theme{
	theme.Cyberpunk, theme.Phosphor, theme.Amethyst, theme.Nord,
	theme.Synthwave, theme.Ember, theme.Glacier, theme.Acid, theme.Gold,
	theme.Christmas,
}

func themeByName(name string) theme.Theme {
	for _, candidate := range themeCommands {
		if strings.EqualFold(candidate.Name, strings.TrimSpace(name)) {
			return candidate
		}
	}
	return theme.Cyberpunk
}

func New() Model {
	persistedSettings, settingsError := settings.Load()
	selectedTheme := themeByName(persistedSettings.Theme)

	searchInput := textinput.New()
	searchInput.Prompt = "search> "
	searchInput.Placeholder = "song, artist or album"
	searchInput.CharLimit = 256
	applyTextInputTheme(&searchInput, selectedTheme)

	nameInput := textinput.New()
	nameInput.Prompt = "name> "
	nameInput.CharLimit = 150
	applyTextInputTheme(&nameInput, selectedTheme)

	serverInputs := newServerInputs()
	for index := range serverInputs {
		applyTextInputTheme(&serverInputs[index], selectedTheme)
	}

	setupFolderInput := textinput.New()
	setupFolderInput.Prompt = "folder> "
	setupFolderInput.CharLimit = 1024
	applyTextInputTheme(&setupFolderInput, selectedTheme)

	musicCache, musicCacheError := musiccache.New(persistedSettings.MusicDir)
	musicStore, musicStoreError := musicstore.New()
	spectrumAnalyzer := spectrum.New()
	appContext, appCancel := context.WithCancel(context.Background())
	m := Model{
		appContext:                 appContext,
		appCancel:                  appCancel,
		now:                        time.Now(),
		colors:                     selectedTheme,
		setupOpen:                  setupNeeded(persistedSettings.Browser),
		setupFolder:                setupFolderInput,
		youtubeMusicLoading:        !setupNeeded(persistedSettings.Browser),
		youtubeMusicSigningIn:      !setupNeeded(persistedSettings.Browser),
		youtubeMusicPlayingIndex:   -1,
		youtubeMusicLoopTrackIndex: -1,
		youtubeMusicShuffle:        persistedSettings.Shuffle,
		youtubeMusicCache:          musicCache,
		youtubeMusicCacheErr:       musicCacheError,
		youtubeMusicCached:         make(map[string]string),
		youtubeMusicPendingIndex:   -1,
		youtubeMusicDownloadIndex:  -1,
		youtubeMusicNextIndex:      -1,
		youtubeMusicCacheSize:      -1,
		youtubeMusicStore:          musicStore,
		youtubeMusicStoreErr:       musicStoreError,
		youtubeMusicPlayCounts:     make(map[string]uint64),
		spectrumAnalyzer:           spectrumAnalyzer,
		coverRender:                &coverRender{},
		listScroll:                 make(map[string]int),
		listRows:                   make(map[string]int),
		youtubeMusicSearchInput:    searchInput,
		youtubeMusicNameInput:      nameInput,
		youtubeMusicEntryIDs:       make(map[string]string),
		persistedSettings:          persistedSettings,
		settingsErr:                settingsError,
		settingsLastSaved:          time.Now(),
		musicRestorePending:        persistedSettings.Music.Valid,
		musicRestoreTrackIndex:     -1,
		server:                     serverapi.New(persistedSettings.Server.URL, persistedSettings.Server.User, persistedSettings.Server.Password),
		serverInputs:               serverInputs,
	}
	m.terminalTitle = m.windowTitle()
	return m
}

// Restart reports whether BMP closed to start the release it installed.
func (m Model) Restart() bool {
	return m.restart
}

// Close cancels background work owned by the application model.
func (m Model) Close() {
	m.saveSettingsNow()
	if m.backgroundCancel != nil {
		m.backgroundCancel()
	}
	if m.youtubeMusicCacheCancel != nil {
		m.youtubeMusicCacheCancel()
	}
	if m.youtubeMusicPlayer != nil {
		_ = m.youtubeMusicPlayer.Close()
	}
	if m.youtubeMusicStore != nil {
		_ = m.youtubeMusicStore.Close()
	}
	if m.appCancel != nil {
		m.appCancel()
	}
}

func (m *Model) applyTheme(selected theme.Theme) {
	m.colors = selected
	m.persistedSettings.Theme = selected.Name
	m.settingsDirty = true
	m.settingsGeneration++
	applyTextInputTheme(&m.youtubeMusicSearchInput, selected)
	applyTextInputTheme(&m.youtubeMusicNameInput, selected)
	applyTextInputTheme(&m.setupFolder, selected)
	for index := range m.serverInputs {
		applyTextInputTheme(&m.serverInputs[index], selected)
	}
}

func applyTextInputTheme(input *textinput.Model, colors theme.Theme) {
	base := lipgloss.NewStyle().Background(colors.Background)
	input.PromptStyle = base.Foreground(colors.Cyan).Bold(true)
	input.TextStyle = base.Foreground(colors.Foreground)
	input.PlaceholderStyle = base.Foreground(colors.Muted)
	input.Cursor.Style = base.Foreground(colors.Foreground)
}

func (m Model) Init() tea.Cmd {
	commands := []tea.Cmd{tea.SetWindowTitle(m.terminalTitle), tick(), readMusicCacheSize(m.youtubeMusicCache)}
	// In order: the saved song resumes, the saved library shows, then BMP
	// signs in and reads it again.
	var startup []tea.Cmd
	if m.persistedSettings.Music.Valid {
		startup = append(startup, func() tea.Msg { return resumeMsg{} })
	}
	if !m.setupOpen {
		var playlists []youtubemusic.Playlist
		if m.youtubeMusicStore != nil && m.youtubeMusicStore.Copy(libraryKey, &playlists) {
			startup = append(startup, func() tea.Msg { return youtubeMusicLibraryMsg{playlists: playlists, saved: true} })
		}
		startup = append(startup, readYouTubeMusicLibrary(m.appContext, m.persistedSettings.Browser, m.youtubeMusicStore))
	}
	if len(startup) > 0 {
		commands = append(commands, tea.Sequence(startup...))
	}
	// Check for an update once startup's own work is under way.
	commands = append(commands, tea.Tick(10*time.Second, func(time.Time) tea.Msg { return updateCheckMsg{} }))
	return tea.Batch(commands...)
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func spectrumTick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(t time.Time) tea.Msg { return spectrumTickMsg(t) })
}

func spectrumRefreshActive(state playback.State) bool {
	return state == playback.StateOpening || state == playback.StateBuffering || state == playback.StatePlaying
}

const libraryKey = "library"

func playlistKey(id string) string {
	return "playlist/" + id
}

func readYouTubeMusicLibrary(parent context.Context, browser string, store *musicstore.Store) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
		defer cancel()
		client, err := youtubemusic.New(ctx, browser)
		if err != nil {
			return youtubeMusicLibraryMsg{err: err}
		}
		// The browser cookie export is done, so yt-dlp is free to update itself.
		go youtubemusic.UpdateYTDLP(parent)
		account, accountErr := client.GetAccount(ctx)
		playlists, err := client.GetLibraryPlaylists(ctx)
		if err != nil {
			return youtubeMusicLibraryMsg{client: client, err: err}
		}
		if accountErr != nil {
			account = youtubemusic.Account{}
		}
		if store != nil {
			_ = store.SaveCopy(libraryKey, playlists)
		}
		return youtubeMusicLibraryMsg{client: client, account: account, playlists: playlists}
	}
}

// openPlaylist shows the playlist id: its saved copy at once, read again
// behind it once signed in, else as read from YouTube Music.
func (m *Model) openPlaylist(id string) tea.Cmd {
	read := readYouTubeMusicPlaylist(m.appContext, m.youtubeMusicClient, m.server, m.youtubeMusicCache, m.youtubeMusicStore, id, false)
	if m.youtubeMusicStore == nil || !m.youtubeMusicStore.Copy(playlistKey(id), nil) {
		return read
	}
	cache, store := m.youtubeMusicCache, m.youtubeMusicStore
	saved := func() tea.Msg {
		var playlist youtubemusic.Playlist
		store.Copy(playlistKey(id), &playlist)
		useDownloadedIDs(&playlist, cache, store)
		return youtubeMusicPlaylistMsg{playlist: playlist, saved: true}
	}
	if m.youtubeMusicClient == nil {
		// Signing in reads the open playlist again.
		return saved
	}
	return tea.Sequence(saved, readYouTubeMusicPlaylist(m.appContext, m.youtubeMusicClient, m.server, cache, store, id, true))
}

func readYouTubeMusicPlaylist(parent context.Context, client *youtubemusic.Client, server *serverapi.Client, cache *musiccache.Cache, store *musicstore.Store, id string, refresh bool) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return youtubeMusicPlaylistMsg{err: errors.New("YouTube Music is not configured"), refresh: refresh}
		}
		ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
		defer cancel()
		playlist, err := client.GetPlaylist(ctx, id)
		if err == nil && store != nil {
			_ = store.SaveCopy(playlistKey(id), playlist)
		}
		useDownloadedIDs(&playlist, cache, store)
		msg := youtubeMusicPlaylistMsg{playlist: playlist, err: err, refresh: refresh}
		if err == nil && server != nil && !playlist.Owned {
			if edits, err := server.Edits(ctx, id); err == nil {
				msg.serverEdits = &edits
			}
		}
		return msg
	}
}

// useDownloadedIDs gives the songs of a playlist that YouTube lists under
// another ID than the one downloaded, such as the music video instead of the
// audio track, the ID of the song in the music folder, so they keep their
// plays and are not downloaded again. Among several downloads of a song, the
// most played stays and the others are deleted.
func useDownloadedIDs(playlist *youtubemusic.Playlist, cache *musiccache.Cache, store *musicstore.Store) {
	if cache == nil {
		return
	}
	songs, err := cache.SongIDs()
	if err != nil {
		return
	}
	listed := make(map[string]bool, len(playlist.Tracks))
	for _, track := range playlist.Tracks {
		listed[track.VideoID] = true
	}
	duplicates := make(map[int]bool)
	for index, track := range playlist.Tracks {
		ids := songs[musiccache.SongKey(track.Title, trackArtistNames(track.Artists))]
		if len(ids) == 0 || len(ids) == 1 && ids[0] == track.VideoID {
			continue
		}
		var counts map[string]uint64
		if store != nil {
			counts, _ = store.Counts(append(slices.Clip(ids), track.VideoID))
		}
		best := ids[0]
		if slices.Contains(ids, track.VideoID) {
			best = track.VideoID
		}
		for _, id := range ids {
			if counts[id] > counts[best] {
				best = id
			}
		}
		for _, id := range ids {
			if id != best {
				cache.Remove(id)
			}
		}
		songs[musiccache.SongKey(track.Title, trackArtistNames(track.Artists))] = []string{best}
		if best != track.VideoID {
			// A song liked both as its audio track and its music video is
			// listed once.
			if listed[best] {
				duplicates[index] = true
				continue
			}
			listed[best] = true
			playlist.Tracks[index].YouTubeID = track.VideoID
			playlist.Tracks[index].VideoID = best
		}
	}
	if len(duplicates) > 0 {
		tracks := playlist.Tracks[:0]
		for index, track := range playlist.Tracks {
			if !duplicates[index] {
				tracks = append(tracks, track)
			}
		}
		playlist.Tracks = tracks
		playlist.TrackCount = len(tracks)
	}
}

func (m Model) Update(msg tea.Msg) (model tea.Model, command tea.Cmd) {
	defer func() {
		updated, ok := model.(Model)
		if !ok {
			return
		}
		title := updated.windowTitle()
		if title == updated.terminalTitle {
			return
		}
		updated.terminalTitle = title
		model = updated
		if command == nil {
			command = tea.SetWindowTitle(title)
		} else {
			command = tea.Batch(command, tea.SetWindowTitle(title))
		}
	}()
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.youtubeMusicSearchInput.Width = max(10, m.width-13)

	case tickMsg:
		previous := m.now
		m.now = time.Time(msg)
		commands := []tea.Cmd{tick()}
		// Ticks arrive every second, so a long wall-clock gap means the system slept.
		if m.now.Round(0).Sub(previous.Round(0)) > 30*time.Second {
			if command := m.recoverMusicAfterSleep(); command != nil {
				commands = append(commands, command)
			}
		}
		if m.youtubeMusicPlayer != nil {
			if command := m.refreshPlayback(); command != nil {
				commands = append(commands, command)
			}
			if spectrumRefreshActive(m.youtubeMusicPlayback.State) && !m.spectrumTicking {
				m.spectrumTicking = true
				commands = append(commands, spectrumTick())
			}
			m.markSettingsDirty()
		}
		if command := m.settingsSaveCommand(m.now); command != nil {
			commands = append(commands, command)
		}
		return m, tea.Batch(commands...)

	case spectrumTickMsg:
		if m.youtubeMusicPlayer == nil {
			m.spectrumTicking = false
			return m, nil
		}
		command := m.refreshPlayback()
		if m.youtubeMusicPlayback.State == playback.StatePlaying {
			m.snowTicks++
		}
		if !spectrumRefreshActive(m.youtubeMusicPlayback.State) {
			m.spectrumTicking = false
			return m, command
		}
		return m, tea.Batch(command, spectrumTick())

	case settingsSavedMsg:
		m.settingsSaving = false
		m.settingsErr = msg.err
		if msg.err == nil {
			if msg.generation == m.settingsGeneration {
				m.settingsDirty = false
			}
			m.settingsLastSaved = msg.savedAt
		}

	case youtubeMusicLibraryMsg:
		if msg.saved {
			m.youtubeMusicLoading = false
			m.youtubeMusicPlaylists = msg.playlists
			m.syncSearchRow()
			restoredPlaylistID := m.persistedSettings.Music.PlaylistID
			if m.musicRestorePending && m.youtubeMusicStore != nil && m.youtubeMusicStore.Copy(playlistKey(restoredPlaylistID), nil) {
				for index, playlist := range m.youtubeMusicPlaylists {
					if playlist.ID == restoredPlaylistID && !searchPlaylist(playlist) {
						m.youtubeMusicPlaylistSelected = index
						m.youtubeMusicLoading = true
						return m, m.openPlaylist(restoredPlaylistID)
					}
				}
			}
			return m, nil
		}
		m.youtubeMusicLoading = false
		m.youtubeMusicSigningIn = false
		m.youtubeMusicErr = msg.err
		m.youtubeMusicClient = msg.client
		m.youtubeMusicAccount = msg.account
		selectedID := ""
		if m.youtubeMusicPlaylistSelected < len(m.youtubeMusicPlaylists) {
			selectedID = m.youtubeMusicPlaylists[m.youtubeMusicPlaylistSelected].ID
		}
		m.youtubeMusicPlaylists = msg.playlists
		m.youtubeMusicPlaylistSelected = min(m.youtubeMusicPlaylistSelected, max(0, len(m.youtubeMusicPlaylists)-1))
		for index, playlist := range m.youtubeMusicPlaylists {
			if playlist.ID == selectedID {
				m.youtubeMusicPlaylistSelected = index
			}
		}
		m.syncSearchRow()
		// An open playlist, such as one shown from its saved copy, stays
		// open while it is read again, which restores the saved song should
		// it wait for the sign-in.
		if msg.err == nil && m.youtubeMusicView == youtubeMusicPlaylistView && m.youtubeMusicPlaylist.ID != "" {
			return m, tea.Batch(m.startServerSync(), readYouTubeMusicPlaylist(m.appContext, m.youtubeMusicClient, m.server,
				m.youtubeMusicCache, m.youtubeMusicStore, m.youtubeMusicPlaylist.ID, !m.musicRestorePending))
		}
		m.youtubeMusicView = youtubeMusicLibraryView
		m.youtubeMusicPlaylist = youtubemusic.Playlist{}
		m.youtubeMusicTrackSelected = 0
		if m.musicRestorePending && m.persistedSettings.Music.PlaylistID != "" {
			restoredPlaylistID := m.persistedSettings.Music.PlaylistID
			for index, playlist := range m.youtubeMusicPlaylists {
				// Search results are not saved, so only the resumed song remains of them.
				if playlist.ID != restoredPlaylistID || searchPlaylist(playlist) {
					continue
				}
				m.youtubeMusicPlaylistSelected = index
				m.youtubeMusicLoading = true
				return m, tea.Batch(readYouTubeMusicPlaylist(m.appContext, m.youtubeMusicClient, m.server, m.youtubeMusicCache, m.youtubeMusicStore, restoredPlaylistID, false), m.startServerSync())
			}
			m.musicRestorePending = false
		}
		if msg.err == nil {
			return m, m.startServerSync()
		}

	case youtubeMusicPlaylistMsg:
		selectedVideoID := ""
		if msg.refresh {
			// A playlist read again behind its saved copy replaces it only
			// while it is open, keeping the selected song.
			if msg.err == nil && m.youtubeMusicQueue.ID == msg.playlist.ID {
				m.youtubeMusicQueueStale = true
			}
			if msg.err != nil || m.youtubeMusicView != youtubeMusicPlaylistView || m.youtubeMusicPlaylist.ID != msg.playlist.ID {
				return m, nil
			}
			if index := m.youtubeMusicTrackSelected; index >= 0 && index < len(m.youtubeMusicPlaylist.Tracks) {
				selectedVideoID = m.youtubeMusicPlaylist.Tracks[index].VideoID
			}
		} else {
			m.youtubeMusicLoading = false
			m.youtubeMusicErr = msg.err
		}
		// Restore is one-shot: it applies only to the saved playlist, and any
		// playlist result, including a failed fetch, ends it. A saved copy
		// leaves it to the playlist read after signing in, unless the song
		// already plays from the music folder.
		restoring := m.musicRestorePending && msg.err == nil && msg.playlist.ID == m.persistedSettings.Music.PlaylistID
		resumed := m.youtubeMusicPlayingVideoID == m.persistedSettings.Music.VideoID || (m.youtubeMusicResolving && m.youtubeMusicPendingIndex < 0)
		if restoring && msg.saved && m.youtubeMusicClient == nil && !resumed {
			restoring = false
		} else {
			m.musicRestorePending = false
		}
		if msg.err == nil {
			m.youtubeMusicEdits = musicstore.Edits{}
			// Owned playlists change on YouTube Music itself, so they keep no edits.
			if m.youtubeMusicStore != nil && !searchPlaylist(msg.playlist) && !msg.playlist.Owned {
				m.youtubeMusicEdits, m.youtubeMusicStoreErr = m.youtubeMusicStore.Edits(msg.playlist.ID)
				m.youtubeMusicEdits = m.newestEdits(msg.playlist.ID, m.youtubeMusicEdits, msg.serverEdits)
			}
			m.rememberEntries(msg.playlist)
			msg.playlist = applyEdits(msg.playlist, m.youtubeMusicEdits)
			m.youtubeMusicPlaylist = msg.playlist
			m.youtubeMusicTrackSelected = 0
			var playCommand tea.Cmd
			// The queue of a resumed song holds only that song until its
			// playlist arrives here and replaces it.
			if m.browsingQueue() && !restoring {
				if m.youtubeMusicQueueStale {
					m.refreshQueue()
					playCommand = m.prefetchNextTrack()
				}
				// Show the queue itself so its rows match the positions playback uses.
				m.youtubeMusicPlaylist = m.youtubeMusicQueue
				m.youtubeMusicPlaylist.Tracks = append([]youtubemusic.Track(nil), m.youtubeMusicQueue.Tracks...)
				m.youtubeMusicTrackSelected = max(0, m.youtubeMusicPlayingIndex)
			}
			for index, playlist := range m.youtubeMusicPlaylists {
				if playlist.ID == msg.playlist.ID {
					m.youtubeMusicPlaylistSelected = index
					break
				}
			}
			m.youtubeMusicView = youtubeMusicPlaylistView
			if m.youtubeMusicCache != nil {
				// Loading the playlist can delete extra copies of its songs.
				m.youtubeMusicCached = make(map[string]string)
				if cachedTracks, cacheErr := m.youtubeMusicCache.Tracks(); cacheErr == nil {
					for _, track := range cachedTracks {
						m.youtubeMusicCached[track.VideoID] = track.Path
					}
				}
			}
			if m.youtubeMusicStore != nil {
				videoIDs := make([]string, 0, len(m.youtubeMusicPlaylist.Tracks))
				for _, track := range m.youtubeMusicPlaylist.Tracks {
					videoIDs = append(videoIDs, track.VideoID)
				}
				m.youtubeMusicPlayCounts, m.youtubeMusicStoreErr = m.youtubeMusicStore.Counts(videoIDs)
			}
			if restoring {
				restored := m.persistedSettings.Music
				index := restored.TrackIndex
				if index < 0 || index >= len(msg.playlist.Tracks) || msg.playlist.Tracks[index].VideoID != restored.VideoID {
					index = -1
					for candidate, track := range msg.playlist.Tracks {
						if track.VideoID == restored.VideoID {
							index = candidate
							break
						}
					}
				}
				if index >= 0 {
					// The song may already play, resumed from the music folder.
					m.queueBrowsedPlaylist()
					m.youtubeMusicTrackSelected = index
					m.youtubeMusicLoopTrackIndex = restored.LoopTrackIndex
					if m.youtubeMusicLoopTrackIndex < 0 || m.youtubeMusicLoopTrackIndex >= len(msg.playlist.Tracks) {
						m.youtubeMusicLoopTrackIndex = -1
					}
					if resumed {
						return m, tea.Batch(m.prefetchNextTrack(), m.coverCommand())
					}
					m.musicRestoreTrackIndex = index
					m.musicRestorePosition = max(0, time.Duration(restored.PositionMillis)*time.Millisecond)
					m.musicRestorePaused = restored.Paused
					playCommand = m.requestYouTubeTrack(index)
				}
			}
			if selectedVideoID != "" {
				for index, track := range m.youtubeMusicPlaylist.Tracks {
					if track.VideoID == selectedVideoID {
						m.youtubeMusicTrackSelected = index
						break
					}
				}
			}
			return m, playCommand
		}

	case youtubeMusicCacheEvent:
		if msg.generation != m.youtubeMusicCacheGeneration {
			return m, nil
		}
		if msg.done {
			m.youtubeMusicCacheEvents = nil
			m.youtubeMusicCacheCancel = nil
			m.youtubeMusicDownloadIndex = -1
			if m.youtubeMusicPendingIndex >= 0 {
				m.youtubeMusicResolving = false
				m.youtubeMusicPendingIndex = -1
			}
			if m.youtubeMusicCacheStatus.phase != musicCacheFailed {
				m.youtubeMusicCacheStatus = youtubeMusicCacheEvent{}
			}
			// Each pause in the queue's downloads lets the server's work go on.
			return m, tea.Batch(readMusicCacheSize(m.youtubeMusicCache), m.prefetchTracks(), m.startUploads(), m.nextBackgroundDownload())
		}
		// The running download's position moves with its song when songs move.
		msg.trackIndex = m.youtubeMusicDownloadIndex
		pending := msg.trackIndex == m.youtubeMusicPendingIndex && msg.trackIndex >= 0 && msg.trackIndex < len(m.youtubeMusicQueue.Tracks) &&
			m.youtubeMusicQueue.Tracks[msg.trackIndex].VideoID == msg.videoID
		m.youtubeMusicCacheStatus = msg
		m.youtubeMusicCacheStatusNow = pending
		commands := make([]tea.Cmd, 0, 2)
		if msg.path != "" && msg.videoID != "" {
			m.youtubeMusicCached[msg.videoID] = msg.path
			if pending {
				commands = append(commands, m.beginCachedYouTubeTrack(msg.trackIndex, msg.path))
			}
		}
		if msg.err != nil && !pending {
			// A failed prefetch is retried only when the track comes up to play.
			m.skipDownload(msg.videoID)
		}
		if msg.err != nil && pending {
			m.youtubeMusicPlaybackErr = msg.err
			m.youtubeMusicPendingIndex = -1
			m.youtubeMusicResolving = false
			commands = append(commands, m.skipFailedTrack(msg.trackIndex))
		}
		// Skipping may have replaced this download; its own waiter is already queued.
		if msg.generation == m.youtubeMusicCacheGeneration && m.youtubeMusicCacheEvents != nil {
			commands = append(commands, waitForYouTubeMusicCacheEvent(m.youtubeMusicCacheGeneration, m.youtubeMusicCacheEvents))
		}
		return m, tea.Batch(commands...)

	case musicCacheSizeMsg:
		if msg.err == nil && msg.cache == m.youtubeMusicCache {
			m.youtubeMusicCacheSize = msg.size
		}

	case youtubeMusicPlaybackMsg:
		if msg.generation != m.youtubeMusicPlayGeneration {
			// A newer request superseded this one; close any session it created.
			if player := msg.player; player != nil && player != m.youtubeMusicPlayer {
				return m, func() tea.Msg {
					_ = player.Close()
					return nil
				}
			}
			return m, nil
		}
		m.youtubeMusicResolving = false
		m.youtubeMusicPlaybackErr = msg.err
		if msg.err != nil {
			log.Printf("%s: play failed: %v", msg.videoID, msg.err)
		}
		if msg.player != nil {
			m.youtubeMusicPlayer = msg.player
		}
		if msg.err == nil {
			if index := msg.trackIndex; index < 0 || index >= len(m.youtubeMusicQueue.Tracks) || m.youtubeMusicQueue.Tracks[index].VideoID != msg.videoID {
				// The queue changed while the song opened, as when a resumed
				// song's playlist arrives; find the song in it.
				msg.trackIndex = slices.IndexFunc(m.youtubeMusicQueue.Tracks, func(track youtubemusic.Track) bool { return track.VideoID == msg.videoID })
			}
			if previous := m.youtubeMusicPlayingIndex; previous != msg.trackIndex {
				history := m.youtubeMusicShuffleHistory
				if count := len(history); m.youtubeMusicShuffleBack && count > 0 && history[count-1] == msg.trackIndex {
					m.youtubeMusicShuffleHistory = history[:count-1]
				} else if m.youtubeMusicShuffle && previous >= 0 {
					m.youtubeMusicShuffleHistory = append(history, previous)
				}
			}
			m.youtubeMusicShuffleBack = false
			m.youtubeMusicFailed = nil
			m.youtubeMusicPlayingIndex = msg.trackIndex
			m.youtubeMusicPlayingVideoID = msg.videoID
			if m.browsingQueue() {
				m.youtubeMusicTrackSelected = msg.trackIndex
			}
			m.youtubeMusicPlayback = m.youtubeMusicPlayer.Snapshot()
			m.logTrack(msg.trackIndex, "playing from %s", m.youtubeMusicPlayback.Position.Round(time.Second))
			commands := []tea.Cmd{applyYouTubeMusicPreferences(
				m.appContext, m.youtubeMusicPlayer, m.persistedSettings.Volume, m.persistedSettings.Muted,
			)}
			if m.youtubeMusicStore != nil {
				count, err := m.youtubeMusicStore.Increment(msg.videoID)
				m.youtubeMusicStoreErr = err
				if err == nil {
					m.youtubeMusicPlayCounts[msg.videoID] = count
				}
			}
			if !m.spectrumTicking {
				m.spectrumTicking = true
				commands = append(commands, spectrumTick())
			}
			commands = append(commands, m.prefetchNextTrack(), m.coverCommand())
			return m, tea.Batch(commands...)
		}

	case youtubeMusicControlMsg:
		m.youtubeMusicPlaybackErr = msg.err
		if msg.err == nil {
			m.youtubeMusicPlayback = msg.snapshot
			m.markSettingsDirty()
		}

	case setupCheckMsg:
		return m, m.handleSetupCheck(msg)

	case coverMsg:
		m.handleCover(msg)

	case updateCheckMsg:
		// The hourly check also syncs with the server, once the library
		// loaded; loading it syncs too.
		var sync tea.Cmd
		if m.youtubeMusicClient != nil {
			sync = m.startServerSync()
		}
		if m.updateChecking {
			return m, tea.Batch(sync, tea.Tick(time.Hour, func(time.Time) tea.Msg { return updateCheckMsg{} }))
		}
		m.updateChecking = true
		return m, tea.Batch(installUpdate(m.appContext, false), sync)

	case serverSyncedMsg:
		return m, m.handleServerSynced(msg)

	case serverReachedMsg:
		m.handleServerReached(msg)
		return m, nil

	case serverUploadedMsg:
		return m, m.handleServerUploaded(msg)

	case backgroundDownloadedMsg:
		return m, m.handleBackgroundDownloaded(msg)

	case backgroundTickMsg:
		return m, m.nextBackgroundDownload()

	case serverCheckMsg:
		return m, m.handleServerCheck(msg)

	case updatedMsg:
		m.updateChecking = false
		if msg.tag != "" {
			m.updateTag = msg.tag
		}
		// A check asked for from the command palette shows its result there,
		// even when it waited on the hourly one.
		if m.updateStatus != "" {
			m.updateStatus = "up to date"
			if msg.err != nil {
				m.updateStatus = "failed: " + msg.err.Error()
			}
		}
		if msg.manual {
			return m, nil
		}
		// BMP tends to stay open, so it checks again every hour.
		return m, tea.Tick(time.Hour, func(time.Time) tea.Msg { return updateCheckMsg{} })

	case playlistSyncMsg:
		return m, m.handleSync(msg)

	case playlistCreatedMsg:
		m.handleCreated(msg)

	case resumeMsg:
		return m, m.resumeFromCache()

	case youtubeMusicSearchTickMsg:
		return m, m.handleSearchTick(msg)

	case youtubeMusicSearchMsg:
		m.handleSearchResults(msg)

	case youtubeMusicURLTrackMsg:
		m.youtubeMusicURLResolving = false
		m.youtubeMusicPlaybackErr = msg.err
		if msg.err == nil && msg.playlistID == "" {
			return m, m.playSearchTracks(msg.track.Title, []youtubemusic.Track{msg.track}, 0)
		}
		if msg.err == nil && msg.playlistID == m.youtubeMusicPlaylist.ID {
			return m, m.addTrack(msg.track)
		}

	case tea.KeyMsg:
		if msg.String() == "ctrl+d" {
			return m, tea.Quit
		}
		if m.setupOpen {
			return m, m.handleSetupKey(msg)
		}
		if m.serverSetupOpen {
			return m, m.handleServerSetupKey(msg)
		}
		if m.youtubeMusicSearchOpen {
			return m, m.handleSearchKey(msg)
		}
		if m.youtubeMusicNaming {
			return m, m.handleNameKey(msg)
		}
		if m.youtubeMusicPicking {
			return m, m.handlePickKey(msg)
		}
		if m.paletteOpen {
			switch msg.String() {
			case "esc", "ctrl+p":
				m.paletteOpen = false
			case "enter":
				m.paletteOpen = false
				switch m.paletteSelected {
				case len(themeCommands):
					m.paletteOpen = true
					m.toggleSnow()
				case len(themeCommands) + 1:
					m.openSetup()
				case len(themeCommands) + 2:
					return m, m.openServerSetup()
				case len(themeCommands) + 3:
					m.paletteOpen = true
					if m.updateTag != "" {
						m.restart = true
						return m, tea.Quit
					}
					m.updateStatus = "checking…"
					if !m.updateChecking {
						m.updateChecking = true
						return m, installUpdate(m.appContext, true)
					}
				default:
					m.applyTheme(themeCommands[m.paletteSelected])
				}
			case "up":
				// The four entries after the themes switch the snow, open
				// setup and the server, and check for updates.
				m.paletteSelected = (m.paletteSelected + len(themeCommands) + 3) % (len(themeCommands) + 4)
			case "down":
				m.paletteSelected = (m.paletteSelected + 1) % (len(themeCommands) + 4)
			}
			return m, nil
		}
		if m.youtubeMusicDeletePending != youtubeMusicDeleteNone {
			switch msg.String() {
			case "d", "D":
				return m, m.confirmYouTubeMusicDelete()
			case "esc":
				m.cancelYouTubeMusicDelete()
				return m, nil
			default:
				m.cancelYouTubeMusicDelete()
			}
		}
		switch msg.String() {
		case "ctrl+p":
			m.paletteOpen = true
			m.paletteSelected = 0
			for index, candidate := range themeCommands {
				if candidate.Name == m.colors.Name {
					m.paletteSelected = index
				}
			}
		case "ctrl+r":
			if !m.youtubeMusicLoading && !m.youtubeMusicSigningIn {
				m.youtubeMusicLoading = true
				m.youtubeMusicSigningIn = true
				m.youtubeMusicErr = nil
				m.youtubeMusicQueueStale = true
				return m, readYouTubeMusicLibrary(m.appContext, m.persistedSettings.Browser, m.youtubeMusicStore)
			}
		case "enter":
			if m.youtubeMusicView == youtubeMusicLibraryView && !m.youtubeMusicLoading && len(m.youtubeMusicPlaylists) > 0 {
				selected := m.youtubeMusicPlaylists[m.youtubeMusicPlaylistSelected]
				if m.youtubeMusicClient == nil && (m.youtubeMusicStore == nil || !m.youtubeMusicStore.Copy(playlistKey(selected.ID), nil)) {
					// Still signing in, with no saved copy to show.
					break
				}
				m.youtubeMusicLoading = true
				m.youtubeMusicErr = nil
				if selected.ID == m.youtubeMusicQueue.ID && !m.youtubeMusicQueueStale {
					// The playing playlist opens as it plays, without a reload.
					queue := m.youtubeMusicQueue
					return m, func() tea.Msg { return youtubeMusicPlaylistMsg{playlist: queue} }
				}
				return m, m.openPlaylist(selected.ID)
			}
			if m.youtubeMusicView == youtubeMusicPlaylistView && !m.youtubeMusicResolving {
				if !m.browsingQueue() {
					m.queueBrowsedPlaylist()
				}
				return m, m.requestYouTubeTrack(m.youtubeMusicTrackSelected)
			}
		case "home", "end", "shift+home", "shift+end":
			if !m.youtubeMusicLoading {
				selected, total, scroll := &m.youtubeMusicPlaylistSelected, len(m.youtubeMusicPlaylists), playlistScroll
				if m.youtubeMusicView == youtubeMusicPlaylistView {
					selected, total, scroll = &m.youtubeMusicTrackSelected, len(m.youtubeMusicPlaylist.Tracks), trackScroll
				}
				// Shift moves a page, keeping one row of the last one in view.
				page := max(1, m.listRows[scroll]-1)
				switch msg.String() {
				case "home":
					*selected = 0
				case "end":
					*selected = total - 1
				case "shift+home":
					*selected -= page
				case "shift+end":
					*selected += page
				}
				*selected = min(max(0, *selected), max(0, total-1))
			}
		case "up":
			if !m.youtubeMusicLoading {
				if m.youtubeMusicView == youtubeMusicLibraryView && m.youtubeMusicPlaylistSelected > 0 {
					m.youtubeMusicPlaylistSelected--
				} else if m.youtubeMusicView == youtubeMusicPlaylistView && m.youtubeMusicTrackSelected > 0 {
					m.youtubeMusicTrackSelected--
				}
			}
		case "down":
			if !m.youtubeMusicLoading {
				if m.youtubeMusicView == youtubeMusicLibraryView && m.youtubeMusicPlaylistSelected < len(m.youtubeMusicPlaylists)-1 {
					m.youtubeMusicPlaylistSelected++
				} else if m.youtubeMusicView == youtubeMusicPlaylistView && m.youtubeMusicTrackSelected < len(m.youtubeMusicPlaylist.Tracks)-1 {
					m.youtubeMusicTrackSelected++
				}
			}
		case "right":
			if m.youtubeMusicPlayer != nil {
				return m, m.requestYouTubeTrack(m.upcomingTrackIndex())
			}
		case "left":
			if m.youtubeMusicPlayer != nil {
				previous := loopingPlaylistTrackIndex(m.youtubeMusicQueue.Tracks, m.youtubeMusicPlayingIndex-1, -1)
				if count := len(m.youtubeMusicShuffleHistory); m.youtubeMusicShuffle && count > 0 {
					previous = m.youtubeMusicShuffleHistory[count-1]
					m.youtubeMusicShuffleBack = true
				}
				return m, m.requestYouTubeTrack(previous)
			}
		case "backspace":
			if m.youtubeMusicView == youtubeMusicPlaylistView {
				m.youtubeMusicView = youtubeMusicLibraryView
				m.youtubeMusicErr = nil
			}
		case " ", "space":
			state := m.youtubeMusicPlayback.State
			stalled := m.youtubeMusicPlayer == nil || state == playback.StateError || state == playback.StateStopped ||
				state == playback.StateEnded || state == playback.StateIdle
			if stalled && m.youtubeMusicPlayingIndex >= 0 {
				// Reopen the track rather than toggling a session that cannot
				// resume, such as one lost to system sleep. Keep any saved
				// position, but play instead of restoring paused.
				m.musicRestorePaused = false
				return m, m.requestYouTubeTrack(m.youtubeMusicPlayingIndex)
			}
			if m.youtubeMusicPlayer != nil {
				return m, toggleYouTubeMusicPlayback(m.appContext, m.youtubeMusicPlayer)
			}
		case "+", "=":
			if m.youtubeMusicPlayer != nil {
				return m, setYouTubeMusicVolume(m.appContext, m.youtubeMusicPlayer, 1)
			}
		case "-":
			if m.youtubeMusicPlayer != nil {
				return m, setYouTubeMusicVolume(m.appContext, m.youtubeMusicPlayer, -1)
			}
		case "alt++", "alt+=":
			if m.youtubeMusicPlayer != nil {
				return m, setYouTubeMusicVolume(m.appContext, m.youtubeMusicPlayer, 5)
			}
		case "alt+-":
			if m.youtubeMusicPlayer != nil {
				return m, setYouTubeMusicVolume(m.appContext, m.youtubeMusicPlayer, -5)
			}
		case "shift+left", "shift+right":
			if m.youtubeMusicPlayer != nil {
				delta := 10 * time.Second
				if msg.String() == "shift+left" {
					delta = -delta
				}
				return m, seekYouTubeMusic(m.appContext, m.youtubeMusicPlayer, delta)
			}
		case "s", "S":
			m.youtubeMusicShuffle = !m.youtubeMusicShuffle
			m.markSettingsDirty()
			// The upcoming track depends on shuffle; pick and fetch it again.
			return m, m.prefetchNextTrack()
		case "/":
			if !m.youtubeMusicLoading {
				return m, m.openSearch()
			}
		case "n", "N":
			if !m.youtubeMusicLoading && m.youtubeMusicClient != nil {
				return m, m.beginNewPlaylist()
			}
		case "pgup", "alt+up", "pgdown", "alt+down":
			if m.youtubeMusicView == youtubeMusicPlaylistView {
				direction := 1
				if msg.String() == "pgup" || msg.String() == "alt+up" {
					direction = -1
				}
				return m, m.moveSelectedTrack(direction)
			}
		case "d", "D":
			if m.youtubeMusicView == youtubeMusicPlaylistView {
				m.beginYouTubeMusicDelete(youtubeMusicDeleteTrack)
			}
		case "l", "L":
			// Loop marks a queue position, so it applies only while browsing the queue.
			if m.youtubeMusicView == youtubeMusicPlaylistView && m.browsingQueue() &&
				m.youtubeMusicTrackSelected >= 0 && m.youtubeMusicTrackSelected < len(m.youtubeMusicPlaylist.Tracks) {
				selected := m.youtubeMusicTrackSelected
				track := m.youtubeMusicPlaylist.Tracks[selected]
				if track.Available && strings.TrimSpace(track.VideoID) != "" {
					if m.youtubeMusicLoopTrackIndex == selected {
						m.youtubeMusicLoopTrackIndex = -1
					} else {
						m.youtubeMusicLoopTrackIndex = selected
					}
					m.markSettingsDirty()
				}
			}
		case "m", "M":
			if m.youtubeMusicPlayer != nil {
				return m, toggleYouTubeMusicMute(m.appContext, m.youtubeMusicPlayer)
			}
		}
	}

	return m, nil
}

func (m Model) View() string {
	if m.width == 0 || m.height == 0 {
		return "Starting BMP…"
	}
	if m.width < 40 || m.height < 10 {
		message := lipgloss.NewStyle().
			Foreground(m.colors.Yellow).
			Background(m.colors.Background).
			Padding(1, 2).
			Render(fmt.Sprintf("BMP needs a larger window\n\ncurrent: %dx%d  minimum: 40x10\n\nCtrl+D quit", m.width, m.height))
		return enforceThemeBackground(message, m.colors.Background)
	}

	if m.setupOpen {
		return enforceThemeBackground(m.setupView(), m.colors.Background)
	}
	if m.serverSetupOpen {
		return enforceThemeBackground(m.serverSetupView(), m.colors.Background)
	}
	if m.paletteOpen {
		return enforceThemeBackground(m.paletteView(), m.colors.Background)
	}

	// Hints come in groups of related keys, in this order: moving around,
	// the view's own actions, playback, play modes, volume, then the app.
	// The footer drops the last ones that do not fit.
	playLabel := "play"
	if m.youtubeMusicPlayback.State == playback.StatePlaying {
		playLabel = "pause"
	}
	var playing, modes, volume []ui.Hint
	if m.youtubeMusicPlayer != nil {
		playing = []ui.Hint{{Key: "space", Label: playLabel}, {Key: "←→", Label: "track"}, {Key: "⇧←→", Label: "seek"}}
		modes = []ui.Hint{{Key: "S", Label: "shuffle"}}
		volume = []ui.Hint{{Key: "+-", Label: "volume"}, {Key: "M", Label: "mute"}}
	}
	general := []ui.Hint{{Key: "^P", Label: "menu"}, {Key: "^D", Label: "quit"}}
	hints := slices.Concat(
		[]ui.Hint{{Key: "↑↓", Label: "select"}, {Key: "↵", Label: "open"}},
		[]ui.Hint{{Key: "/", Label: "search"}, {Key: "N", Label: "new playlist"}, {Key: "^R", Label: "refresh"}},
		playing, modes, volume, general,
	)
	if m.youtubeMusicNaming {
		next := "create"
		if len(m.youtubeMusicPickTracks) > 0 {
			next = "pick songs"
		}
		hints = []ui.Hint{{Key: "↵", Label: next}, {Key: "esc", Label: "cancel"}}
	} else if m.youtubeMusicPicking {
		hints = []ui.Hint{{Key: "↑↓"}, {Key: "space", Label: "tick"}, {Key: "A", Label: "all"}, {Key: "↵", Label: "create"}, {Key: "esc", Label: "cancel"}}
	} else if m.youtubeMusicSearchOpen {
		pick := "play"
		if m.youtubeMusicSearchAdding {
			pick = "add"
		}
		hints = []ui.Hint{{Key: "↑↓"}, {Key: "↵", Label: pick}, {Key: "esc", Label: "close"}}
	} else if m.youtubeMusicDeletePending != youtubeMusicDeleteNone {
		hints = []ui.Hint{{Key: "D", Label: "delete to confirm"}, {Key: "esc", Label: "cancel"}}
	} else if m.youtubeMusicView == youtubeMusicPlaylistView {
		actions := []ui.Hint{{Key: "/", Label: "search"}}
		if m.editable() {
			actions = []ui.Hint{{Key: "/", Label: "add"}, {Key: "PgUp/Dn", Label: "move"}, {Key: "D", Label: "delete"}}
		}
		actions = append(actions, ui.Hint{Key: "N", Label: "new from this"})
		if m.browsingQueue() {
			modes = append(modes, ui.Hint{Key: "L", Label: "loop"})
		}
		hints = slices.Concat(
			[]ui.Hint{{Key: "↑↓"}, {Key: "↵", Label: "play"}, {Key: "⌫", Label: "back"}},
			actions, playing, modes, volume, general,
		)
	}
	folderSize := ""
	if m.youtubeMusicCacheSize >= 0 {
		folderSize = "MUSIC FOLDER " + formatBytes(m.youtubeMusicCacheSize)
	}
	// A dot shows the BMP server: green once reached, red when it is not.
	serverDot := ""
	if m.server != nil {
		color := m.colors.Muted
		switch {
		case m.serverErr != nil:
			color = m.colors.Red
		case m.serverSongs != nil:
			color = m.colors.Green
		}
		serverDot = lipgloss.NewStyle().Foreground(color).Background(m.colors.Background).Render("●")
	}
	if m.updateTag != "" {
		folderSize = "UPDATED TO " + m.updateTag + " · CTRL+P TO RESTART"
	}
	panel := ui.Panel("MUSIC", serverDot, m.musicMainView(m.width, m.height), m.width, m.height, true, m.colors, folderSize, hints...)

	rendered := lipgloss.NewStyle().Background(m.colors.Background).Render(panel)
	return m.withCover(m.withSnow(enforceThemeBackground(rendered, m.colors.Background)))
}

func (m Model) paletteView() string {
	boxWidth := min(64, m.width-8)
	lines := []string{
		lipgloss.NewStyle().Foreground(m.colors.Magenta).Bold(true).Render("COMMAND PALETTE"),
		"",
		lipgloss.NewStyle().Foreground(m.colors.Muted).Render("THEMES"),
	}
	for index, candidate := range themeCommands {
		cursor := "  "
		if index == m.paletteSelected {
			cursor = lipgloss.NewStyle().Foreground(m.colors.Magenta).Bold(true).Render("> ")
		}
		label := "theme " + strings.ToLower(candidate.Name)
		if candidate.Name == m.colors.Name {
			label += "  ✓"
		}
		style := lipgloss.NewStyle().Foreground(m.colors.Foreground).Bold(index == m.paletteSelected)
		lines = append(lines, cursor+style.Render(label))
	}
	snowCursor := "  "
	if m.paletteSelected == len(themeCommands) {
		snowCursor = lipgloss.NewStyle().Foreground(m.colors.Magenta).Bold(true).Render("> ")
	}
	snowLabel := "snow while playing"
	if m.persistedSettings.Snow {
		snowLabel += "  ✓"
	}
	cursor := "  "
	if m.paletteSelected == len(themeCommands)+1 {
		cursor = lipgloss.NewStyle().Foreground(m.colors.Magenta).Bold(true).Render("> ")
	}
	serverCursor := "  "
	if m.paletteSelected == len(themeCommands)+2 {
		serverCursor = lipgloss.NewStyle().Foreground(m.colors.Magenta).Bold(true).Render("> ")
	}
	updateCursor := "  "
	if m.paletteSelected == len(themeCommands)+3 {
		updateCursor = lipgloss.NewStyle().Foreground(m.colors.Magenta).Bold(true).Render("> ")
	}
	updateLabel := "check for updates"
	if m.updateTag != "" {
		updateLabel = "restart into " + m.updateTag
	} else if m.updateStatus != "" {
		updateLabel += " · " + m.updateStatus
	}
	lines = append(lines, "", lipgloss.NewStyle().Foreground(m.colors.Muted).Render("SETUP"),
		snowCursor+lipgloss.NewStyle().Foreground(m.colors.Foreground).Bold(m.paletteSelected == len(themeCommands)).Render(snowLabel),
		cursor+lipgloss.NewStyle().Foreground(m.colors.Foreground).Bold(m.paletteSelected == len(themeCommands)+1).Render("browser and music folder"),
		serverCursor+lipgloss.NewStyle().Foreground(m.colors.Foreground).Bold(m.paletteSelected == len(themeCommands)+2).Render("BMP server (share with phones)"),
		updateCursor+lipgloss.NewStyle().Foreground(m.colors.Foreground).Bold(m.paletteSelected == len(themeCommands)+3).Render(updateLabel))
	lines = append(lines, "", ui.Shortcuts(m.colors,
		ui.Hint{Key: "↑↓", Label: "select"},
		ui.Hint{Key: "↵", Label: "apply"},
		ui.Hint{Key: "esc", Label: "close"},
	))
	content := strings.Join(lines, "\n")
	box := lipgloss.NewStyle().
		Width(boxWidth).
		Padding(0, 2).
		Border(lipgloss.DoubleBorder()).
		BorderForeground(m.colors.Magenta).
		Foreground(m.colors.Foreground).
		Background(m.colors.Background).
		Render(content)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box,
		lipgloss.WithWhitespaceBackground(m.colors.Background))
}
