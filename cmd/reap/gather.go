package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/thousandflowers/skillreaper/internal/clock"
	"github.com/thousandflowers/skillreaper/internal/cost"
	"github.com/thousandflowers/skillreaper/internal/evidence"
	"github.com/thousandflowers/skillreaper/internal/mute"
	"github.com/thousandflowers/skillreaper/internal/override"
	"github.com/thousandflowers/skillreaper/internal/platform"
	"github.com/thousandflowers/skillreaper/internal/prune"
	"github.com/thousandflowers/skillreaper/internal/report"
	"github.com/thousandflowers/skillreaper/internal/scan"
	"github.com/thousandflowers/skillreaper/internal/usage"
)

// dedupeByPath drops the same item found twice: ProseDirs names prose files
// that ScanProse already inventories, and listing one twice would double-count
// its tokens. Name is part of the key because several MCP servers legitimately
// share the config file that declares them — keying on the path alone would
// collapse them into one.
//
// Prose is one file however many tools read it, so its key leaves the platform
// out: the first platform to list it holds its weight, and the same CLAUDE.md is
// not added to the total once per tool.
// uniqueWarnings keeps the first of each warning. The plugin registry is read
// once for skills, once for agents and once for servers, and each reading says
// what is wrong with it.
func uniqueWarnings(warns []scan.Warning) []scan.Warning {
	seen := map[scan.Warning]bool{}
	var out []scan.Warning
	for _, w := range warns {
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

// parseCutoff is where the parsers start counting: the start, in UTC, of the
// day the window opens on. A parse is cached for the day, so it must not
// depend on the minute it ran at.
func parseCutoff(cutoff time.Time) time.Time { return cutoff.UTC().Truncate(24 * time.Hour) }

func dedupeByPath(items []scan.Item) []scan.Item {
	seen := make(map[string]bool, len(items))
	out := items[:0]
	for _, it := range items {
		platformKey := it.Platform
		if it.Category == scan.CatProse {
			platformKey = ""
		}
		// the source too: one config file declares a server of the same name in
		// several projects, and each is a server of its own
		key := string(it.Category) + "\x00" + platformKey + "\x00" + it.Path + "\x00" + it.Name + "\x00" + it.Source
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, it)
	}
	return out
}

// detectPlatforms is platform.Detect behind a variable so a test can supply a
// fixed platform set instead of whatever happens to be installed on the machine
// running the suite.
var detectPlatforms = platform.Detect

// gather runs every scanner plus transcript parsers across all
// detected platforms and joins the result into a report.
func gather(opts options) (*report.Report, error) {
	started := time.Now()
	// A mistyped path is said: read as an empty stack it hides every server.
	// Said here, by what reads the files, and not to `reap version`.
	if opts.claudeJSONGiven {
		if info, err := os.Stat(opts.claudeJSON); err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("no config file at %s", opts.claudeJSON)
		}
	}
	if info, err := os.Stat(opts.claudeDir); opts.claudeDirExplicit && err == nil && !info.IsDir() {
		return nil, fmt.Errorf("%s is a file, and --claude-dir takes a folder", opts.claudeDir)
	}
	var platforms []platform.Info

	if opts.claudeDirExplicit {
		// Override mode: --claude-dir was provided (test fixture or manual).
		p := platform.Info{
			ID:             platform.ClaudeCode,
			Name:           "Claude Code",
			ConfigDirAbs:   opts.claudeDir,
			ConfigFileAbs:  opts.claudeJSON,
			HasSkills:      true,
			HasAgents:      true,
			HasMCP:         true,
			HasHooks:       true,
			HasProse:       true,
			HasTranscripts: true,
			TranscriptType: "jsonl",
			TranscriptDirs: []string{filepath.Join(opts.claudeDir, "projects")},
		}
		if _, err := os.Stat(p.ConfigDirAbs); err != nil {
			return nil, fmt.Errorf("no Claude Code installation found at %s", opts.claudeDir)
		}
		platforms = append(platforms, p)
	} else {
		platforms = detectPlatforms()
		if len(platforms) == 0 {
			return nil, fmt.Errorf("no supported AI coding platform found")
		}
		for i, p := range platforms {
			if p.ID == platform.ClaudeCode && opts.claudeJSONGiven {
				platforms[i].ConfigFileAbs = opts.claudeJSON
			}
		}
	}

	var items []scan.Item
	var warns []scan.Warning
	cwd, _ := os.Getwd()
	root := ""
	collect := func(i []scan.Item, w []scan.Warning) {
		for k := range i {
			i[k].RootDir = root
		}
		items = append(items, i...)
		warns = append(warns, w...)
	}

	for _, p := range platforms {
		dir := p.ConfigDirAbs
		pid := string(p.ID)
		root = dir

		// The platform table says what each tool has; a folder named the same way
		// under a tool that does not read it is not part of its stack.
		if p.HasSkills {
			collect(scan.ScanSkillsIn(dir, pid, p.NestedSkills))
			for _, extra := range p.SkillDirs {
				if extra != filepath.Join(dir, "skills") {
					collect(scan.ScanDeclaredSkills(extra, pid))
				}
			}
		}
		if p.HasAgents {
			collect(scan.ScanAgents(dir, pid))
		}
		if p.HasMCP {
			collect(scan.ScanMCP(p.ConfigFileAbs, dir, pid, p.ConfigFormat))
		}
		if p.HasHooks {
			collect(scan.ScanHooks(dir, pid))
		}
		projectDir := ""
		if p.ReadsProjectCLAUDE {
			projectDir = cwd
		}
		if p.HasProse {
			collect(scan.ScanProse(dir, projectDir, pid))
		}

		for _, prosePath := range p.ProseDirs {
			info, err := os.Stat(prosePath)
			if err != nil {
				continue
			}
			if info.IsDir() {
				// ScanProse takes the directory holding rules/, not rules/ itself.
				collect(scan.ScanProse(filepath.Dir(prosePath), "", pid))
			} else {
				collect(scan.ScanProseFile(prosePath, pid), nil)
			}
		}
	}

	items = dedupeByPath(items)

	cutoff, window := evidenceWindow(opts)

	var st *usage.Stats
	// The durable evidence record, loaded before any parsing so transcripts
	// already counted are not counted twice.
	digestPath := evidence.Path(opts.claudeDir)
	digest, digestErr := evidence.LoadChecked(digestPath)
	_, statErr := os.Stat(digestPath)
	// The cache of a parse is only as good as the record it was folded into:
	// with no record (a first run, one that could not be written) every
	// transcript is read again, or a use before the window is lost with it.
	digestThere, keepDigest, pastUsesLost := statErr == nil && digestErr == nil, false, false
	if digestErr != nil {
		// Set aside, never written over: what it knew may be read again by a
		// newer reap, or by hand.
		aside := digestPath + ".unreadable"
		if err := os.Rename(digestPath, aside); err != nil {
			aside, keepDigest = digestPath, true
		}
		pastUsesLost = true
		warns = append(warns, scan.Warning{Path: aside, Msg: fmt.Sprintf(
			"the record of past uses could not be read (%v) and is kept here; uses older than the transcripts on disk are not known in this run, so unused items are shown as REVIEW, not REAP/MUTE.", digestErr)})
	}
	digestDirty := false

	evidenceBlind := map[string]bool{}
	blindReason := map[string]string{}
	historyUnread := map[string]string{} // there, and could not be read: see report.Opts.HistoryUnread
	perPlatform := map[string]*usage.Stats{}
	// cleanupPeriodDays governs Claude Code's transcripts and nothing else, so
	// the corpus it is compared against has to be Claude Code's alone. The
	// merged Stats spans every platform scanned, and other agents keep their
	// own history under their own rules — comparing that against this setting
	// reports a horizon that does not apply to it.
	claudeCorpus := usage.NewStats(opts.days)
	for _, p := range platforms {
		pid := string(p.ID)
		parsedAny := false
		var sqliteErr error
		mergeParsed := func(parsed *usage.Stats) {
			// A walk that found no session of this platform is no evidence, even
			// if it returned cleanly: its items must not be judged on the sessions
			// of some other platform.
			parsedAny = parsedAny || parsed.Sessions > 0
			if perPlatform[pid] == nil {
				perPlatform[pid] = usage.NewStats(opts.days)
			}
			mergeStats(perPlatform[pid], parsed)
			perPlatform[pid].ObserveCorpus(parsed.OldestTranscript, parsed.NewestTranscript)
			if p.ID == platform.ClaudeCode {
				claudeCorpus.ObserveCorpus(parsed.OldestTranscript, parsed.NewestTranscript)
			}
			if why, unread := unreadHistory(parsed, nil); unread {
				historyUnread[pid] = why // a use may be in the part that was lost
			}
			if parsed.IncompleteEvidence && !evidenceBlind[pid] {
				evidenceBlind[pid] = true
				blindReason[pid] = "at least one transcript record exceeded the parser limit or could not be read"
				warns = append(warns, scan.Warning{
					Path:     p.ConfigDirAbs,
					Msg:      fmt.Sprintf("%s usage evidence is incomplete because at least one transcript record exceeded the parser limit or could not be read; %s as REVIEW, not REAP/MUTE.", p.Name, heldAsReview(p, true)),
					Advisory: true,
				})
			}
			if parsed.PositiveOnly && parsed.Sessions > 0 && !evidenceBlind[pid] {
				evidenceBlind[pid] = true
				blindReason[pid] = "its history shows what fired but not everything that was used, so no fire proves nothing"
				warns = append(warns, scan.Warning{
					Path:     p.ConfigDirAbs,
					Msg:      fmt.Sprintf("%s: %s; its used items show as used and the rest are shown as REVIEW, not REAP/MUTE.", p.Name, blindReason[pid]),
					Advisory: true,
				})
			}
			if st == nil {
				st = usage.NewStats(opts.days)
			}
			mergeStats(st, parsed)
		}
		switch p.TranscriptType {
		case "codex-jsonl":
			// Sources get a prefix because an earlier version recorded these files
			// with no fires in them, and that record must not stop them being read.
			scoped := func(id string) string { return pid + ":" + id }
			for _, td := range p.TranscriptDirs {
				needs := func(id string) bool { return !digest.HasSource(scoped(id)) }
				observe := func(id string, one *usage.Stats) {
					folded(digest, scoped(id), pid, one)
					digestDirty = true
				}
				if opts.namedWindow() {
					needs, observe = nil, nil // the record of past uses is kept by ordinary runs
				}
				if parsed, err := usage.ParseCodex(td, window, needs, observe); err == nil {
					mergeParsed(parsed)
				}
			}
		case "jsonl":
			// Parsing the corpus is what costs: on an 800-transcript, 345 MB
			// tree, walking and stat-ing takes 22 ms and reading every byte
			// 0.33 s, while a full run takes about five seconds. Every
			// subcommand paid that in full, so `reap why <one item>` re-read
			// the whole corpus to answer a question about a single row.
			//
			// The fingerprint is built from stat alone and covers the file
			// set, sizes, modification times and the window. Transcripts are
			// append-only and a new session is a new file, so any change to
			// the evidence changes it. Anything unexpected is a miss.
			fp := ""
			if !opts.noCache && !opts.namedWindow() {
				fp = usage.Fingerprint(p.TranscriptDirs, opts.days)
				if cached, ok := usage.LoadCache(opts.claudeDir, fp); ok && digestThere {
					mergeParsed(cached)
					break
				}
			}
			var forCache *usage.Stats
			for _, td := range p.TranscriptDirs {
				// Fold each transcript into the durable digest as it is read.
				// Transcripts older than the platform's retention period are
				// deleted, so this is the only place evidence about anything
				// used less often than that can ever accumulate.
				needs := func(id string) bool { return !digest.HasSource(id) }
				observe := func(id string, one *usage.Stats) {
					digestDirty = folded(digest, id, pid, one) || digestDirty
				}
				if opts.namedWindow() {
					needs, observe = nil, nil // the record of past uses is kept by ordinary runs
				}
				parsed, err := usage.ParseObserving(td, window, needs, observe)
				if err != nil {
					// A directory that failed to parse means the cache would
					// describe less than the corpus does. Do not store it.
					fp = ""
					continue
				}
				if forCache == nil {
					forCache = parsed
				} else {
					mergeStats(forCache, parsed)
				}
				mergeParsed(parsed)
			}
			// Not a partial read: its cause may be gone by the next run (a
			// file made readable keeps its size and date, and its fingerprint).
			if fp != "" && forCache != nil && !forCache.IncompleteEvidence && p.ID == platform.ClaudeCode {
				usage.SaveCache(opts.claudeDir, fp, forCache)
			}
		case "sqlite":
			if p.TranscriptDB != "" {
				parsed, err := usage.ParseSQLite(p.TranscriptDB, window)
				sqliteErr = err
				if parsed != nil {
					mergeParsed(parsed)
				}
				if why, unread := unreadHistory(parsed, err); unread {
					historyUnread[pid] = why
				}
				if readFailureIsNews(parsed, err) {
					warns = append(warns, scan.Warning{Path: p.TranscriptDB,
						Msg: fmt.Sprintf("%s SQLite evidence could not be read: %v", p.Name, err)})
				}
			}
		}
		// A platform that yielded no usable evidence is "evidence-blind", and
		// there are two ways to get there: it advertises transcripts and none
		// could be read (OpenCode without the sqlite3 CLI, or no session files
		// on disk), or it exposes no transcripts at all, in which case no
		// amount of scanning will ever produce evidence about its items.
		// Either way the items must not be REAP'd or MUTE'd against a session
		// count that belongs to some other platform, so flag it and say why.
		// Not when it was already said that part of it could not be read:
		// "no session transcripts were found" is then false.
		if !parsedAny && !evidenceBlind[pid] {
			reason := "no session transcripts were found in " + windowWords(opts)
			switch {
			case !p.HasTranscripts:
				reason = "it exposes no session transcripts at all, so nothing can be observed about its items"
			case p.TranscriptType == "sqlite":
				if why, unread := unreadHistory(nil, sqliteErr); unread {
					reason = why
				} else {
					reason = fmt.Sprintf("no session history was found (looked in %s)", p.TranscriptDBTried)
				}
			case p.TranscriptType != "jsonl" && p.TranscriptType != "codex-jsonl":
				reason = fmt.Sprintf("its transcripts use a format skillreaper does not parse yet (%s)", p.TranscriptType)
				historyUnread[pid] = reason
			}
			evidenceBlind[pid] = true
			blindReason[pid] = reason
			_, unread := historyUnread[pid]
			warns = append(warns, scan.Warning{
				Path:     p.ConfigDirAbs,
				Msg:      fmt.Sprintf("%s usage is not counted because %s; %s as REVIEW, not REAP/MUTE.", p.Name, reason, heldAsReview(p, unread)),
				Advisory: true,
			})
		}
	}
	if st == nil {
		st = usage.NewStats(opts.days)
	}
	if w, ok := corpusWarning(opts, claudeCorpus); ok {
		warns = append(warns, w)
	} else if w, ok := retentionWarning(opts, claudeCorpus); ok && !opts.namedWindow() {
		warns = append(warns, w)
	}
	if at, isPinned := clock.Pinned(); isPinned {
		newest := st.NewestTranscript // of every tool: each keeps its own
		for _, tool := range perPlatform {
			if tool.NewestTranscript.After(newest) {
				newest = tool.NewestTranscript
			}
		}
		if w, ok := pinnedClockWarning(at, time.Now(), newest, opts.claudeDir); ok {
			warns = append(warns, w)
		}
	}
	stampMuted, _ := mutedSet(opts.claudeDir, items)
	// Stamped with the real time, taken before the verdicts' own "now": a run
	// under a pinned clock must not write a date the next run reads as old,
	// and an item found a moment ago is not "installed in the future".
	if stampFirstSeen(digest, items, stampMuted, started) {
		digestDirty = true
	}
	if digestDirty {
		// A failure to persist is not worth interrupting a report for: the
		// run is still correct, it simply did not extend the record.
		if keepDigest {
			// the unreadable record could not be moved aside: it is not written over
		} else if err := evidence.Save(digestPath, digest); err != nil {
			warns = append(warns, scan.Warning{Path: digestPath, Advisory: true, Msg: fmt.Sprintf(
				"the record of past uses could not be written (%v): a use seen today is forgotten once its transcript is deleted.", err)})
		}
	}

	keepSet, keepErr := override.KeepSet(opts.claudeDir)
	if keepErr != nil {
		warns = append(warns, scan.Warning{Path: override.Path(opts.claudeDir),
			Msg: fmt.Sprintf("the keep list cannot be read, so nothing is protected by it in this report: %v", keepErr)})
	}
	home, _ := os.UserHomeDir()
	// The projects sessions ran in have memory files, agents and hooks of
	// their own: read from wherever reap is run, or a verdict depends on it.
	projects, closed := sessionProjects(st, platform.InstallRoots(opts.claudeDir))
	claudeMD, unreadMD := scan.LoadClaudeMDChecked(cwd, home, opts.claudeDir, projects...)
	unreadMD = append(unreadMD, closed...) // a closed project's memory files are unread ones
	warns = append(warns, unreadMD...)
	projectLoaded, projectRunIn, projectUnread := projectLoads(projects, opts.claudeDir)
	protectionUnread := cmp.Or(scan.UnreadProtection(opts.claudeDir), projectUnread)
	if protectionUnread != "" {
		warns = append(warns, scan.Warning{Path: opts.claudeDir, Msg: protectionUnread + ": unused skills and agents are shown as REVIEW, not REAP/MUTE."})
	}
	if len(closed) > 0 { // said above, once for each; here it holds the agents too
		protectionUnread = cmp.Or(protectionUnread, scan.SafeText(closed[0].Path)+" could not be entered, and may say that it is at work")
	}
	if pastUsesLost {
		for _, p := range platforms {
			if pid := string(p.ID); !evidenceBlind[pid] {
				evidenceBlind[pid] = true
				blindReason[pid] = "the record of past uses could not be read, so a use older than the transcripts on disk is not known"
			}
		}
	}

	names := map[string]string{}
	for _, p := range platform.All() {
		names[string(p.ID)] = p.Name
	}
	muted, muteLost := mutedSet(opts.claudeDir, items)
	price, priceBasis := pricing(opts, st)
	// Every configured server, as the record of past uses names it: a call
	// kept whole there belongs to the longest name that begins it.
	servers := map[string][]string{}
	for _, it := range items {
		if it.Category == scan.CatMCP {
			servers[it.Platform] = append(servers[it.Platform], scopedName(it.Platform, usage.MCPServerKey(it.Name)))
		}
	}
	readers := folderReaders(opts.claudeDir, home)
	if opts.claudeDirExplicit && len(readers) > 0 {
		// --claude-dir reads Claude Code alone. A tool installed here that
		// loads this folder too was not read: a skill may be in use there.
		for _, p := range detectPlatforms() {
			if p.ReadsClaudeSkills && p.ID != platform.ClaudeCode {
				why := "its history is not read when --claude-dir is given"
				historyUnread[string(p.ID)] = why
				warns = append(warns, scan.Warning{Path: p.ConfigDirAbs, Advisory: true, Msg: fmt.Sprintf(
					"%s loads the skills of this folder too, and %s: unused skills here are shown as REVIEW, not REAP/MUTE. Run reap without --claude-dir to read it.", p.Name, why)})
			}
		}
	}
	built := report.Build(items, st, uniqueWarnings(warns), report.Opts{
		SkillFolderReaders: readers,
		PlatformNames:      names,
		PriceBasis:         priceBasis,
		PrunedCopies:       prunedCopies(opts.claudeDir),
		// The durable record, consulted so an item that fired before the
		// retention sweep is not mistaken for one that never fired at all.
		History: func(platformID, category, name string) (int, time.Time, bool) {
			// a server's name is exact; a skill's or an agent's is not
			r, ok := digest.LookupFold(category, scopedName(platformID, name))
			if category == string(scan.CatMCP) {
				r, ok = digest.LookupServer(category, scopedName(platformID, name), servers[platformID])
			}
			if !ok || r.Uses == 0 {
				return 0, time.Time{}, false
			}
			return r.Uses, r.Last, true
		},

		MinSessions:        opts.minSessions,
		GraceDays:          opts.graceDays,
		MinTokens:          opts.minTokens,
		Model:              opts.model,
		PricePerMTok:       price,
		Cutoff:             cutoff,
		Since:              boundOrNil(opts.from),
		Until:              boundOrNil(opts.to),
		WindowDays:         opts.days,
		KeepSet:            keepSet,
		EvidenceBlind:      evidenceBlind,
		BlindReason:        blindReason,
		HistoryUnread:      historyUnread,
		ClaudeMDUnread:     len(unreadMD) > 0,
		ProtectionUnread:   protectionUnread,
		ProjectLoaded:      projectLoaded,
		ProjectSkillAgents: projectRunIn,
		PerPlatform:        perPlatform,
		RetentionDays:      retentionFor(opts.claudeDir),
		ClaudeMDLines:      claudeMD,
		MuteThreshold:      opts.muteThreshold,
		MuteMinTokens:      opts.muteMinTokens,
		Muted:              muted,
		MuteLost:           muteLost,
		PruneLost:          prunedPluginItems(opts.claudeDir),
	})
	if _, err := mute.Entries(opts.claudeDir); err != nil {
		// Without the list a muted skill reads as any other, and its uses as proof.
		built.Warnings = append(built.Warnings, scan.Warning{Path: filepath.Join(opts.claudeDir, "reaped", "muted", "state.json"), Msg: err.Error()})
	}
	return built, nil
}

// mutedSet sorts the items reap has muted by what is true of the file now: still
// without a description is muted, with one again is a mute that was lost. Muting
// is per file, so the same name elsewhere is neither. State records resolved
// paths, so each item's path is resolved to compare. Unreadable state sets nothing
// apart: the skills are then judged like any other, and reap unmute reports it.
func mutedSet(claudeDir string, items []scan.Item) (muted, lost map[string]bool) {
	entries, err := mute.Entries(claudeDir)
	if err != nil || len(entries) == 0 {
		return nil, nil
	}
	recorded := make(map[string]bool, len(entries))
	// A plugin update moves a muted file to a new version folder and drops the
	// old one: the entry's file is gone, and the same skill is at a path with
	// the same key once the version is taken out.
	movedByUpdate := map[string]bool{}
	for _, e := range entries {
		recorded[e.Path] = true
		if key, ok := mute.VersionlessKey(e.Path); ok && mute.Vanished(claudeDir, e) {
			movedByUpdate[key] = true
		}
	}
	muted, lost = map[string]bool{}, map[string]bool{}
	for _, it := range items {
		if it.Path == "" {
			continue
		}
		p, err := filepath.EvalSymlinks(it.Path)
		if err != nil {
			continue
		}
		if key, ok := mute.VersionlessKey(p); !recorded[p] && ok && movedByUpdate[key] && mute.Strippable(p) {
			lost[it.Path] = true
			continue
		}
		if !recorded[p] {
			continue
		}
		if mute.Strippable(p) {
			lost[it.Path] = true
		} else {
			muted[it.Path] = true
		}
	}
	return muted, lost
}

// pricing is the input price behind the money figures, and what it rests on. A
// price asked for wins; next comes the mix of models the transcripts show, and
// only without either a stated assumption.
func pricing(opts options, st *usage.Stats) (float64, string) {
	if opts.priceChosen {
		return opts.price, ""
	}
	if blended, ok := cost.Blended(st.ModelUse); ok {
		return blended, "the models in your transcripts"
	}
	return opts.price, "assumed, " + cost.DefaultModel
}

// prunedCopies maps where each pruned item came from to its manifest id, so a
// live item with a copy in quarantine can say so.
func prunedCopies(claudeDir string) map[string]string {
	entries, err := prune.LoadManifest(claudeDir)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, e := range entries {
		if !e.Restored && !prune.NeverMoved(e) && e.From != "" {
			out[e.From] = e.ID
		}
	}
	return out
}

// prunedPluginItems is every plugin item in quarantine, by the key report.Build
// looks for: any row of that key is one an update brought back.
func prunedPluginItems(claudeDir string) map[string]bool {
	entries, err := prune.LoadManifest(claudeDir)
	if err != nil {
		return nil
	}
	out := map[string]bool{}
	for _, e := range entries {
		if !e.Restored && !prune.NeverMoved(e) && report.IsPluginSource(e.Source) {
			out[report.PruneLostKey(e.Platform, e.Category, e.Source, e.Name)] = true
		}
	}
	return out
}

// retentionFor is Claude Code's transcript retention for a directory.
func retentionFor(claudeDir string) int {
	days, _ := scan.RetentionDays(claudeDir)
	return days
}

// scopedName is an item's key in the durable digest. Each platform has its own
// record, as a use in one tool says nothing about the copy in another. Claude
// Code's keys stay bare, so digests already on disk keep their meaning.
func scopedName(platformID, name string) string {
	if platformID == "" || platformID == string(platform.ClaudeCode) {
		return name
	}
	return platformID + "|" + name
}

// scopedObservation returns o with its names under the platform's keys.
func scopedObservation(platformID string, o evidence.Observation) evidence.Observation {
	scope := func(in map[string]map[string]int) map[string]map[string]int {
		out := make(map[string]map[string]int, len(in))
		for cat, byName := range in {
			out[cat] = make(map[string]int, len(byName))
			for name, n := range byName {
				out[cat][scopedName(platformID, name)] = n
			}
		}
		return out
	}
	last := make(map[string]map[string]time.Time, len(o.Last))
	for cat, byName := range o.Last {
		last[cat] = make(map[string]time.Time, len(byName))
		for name, t := range byName {
			last[cat][scopedName(platformID, name)] = t
		}
	}
	return evidence.Observation{Uses: scope(o.Uses), Errors: scope(o.Errors), At: o.At, Last: last}
}

// mergeStats combines two usage stats into dst.
// corpusReachesHorizon is how close the corpus span must come to the retention
// window before the sweep is treated as actively trimming it. Below this, a
// short corpus means the user started recently, and telling them evidence is
// being destroyed would be a false alarm — the fastest way to teach someone to
// ignore every warning the tool prints.
const corpusReachesHorizon = 0.9

// retentionWarning describes the transcript retention horizon when it changes
// what a verdict can mean. Claude Code deletes transcripts older than
// cleanupPeriodDays, so that setting — not --days — is the real ceiling on how
// far back "never used" can reach, and nothing in the report said so.
//
// Two situations are worth saying out loud, and a third deliberately is not:
// asking for a window longer than the retention (the window cannot be
// satisfied), and a corpus that already reaches the horizon (the sweep is
// deleting evidence now). A corpus far shorter than the horizon is just a
// young installation and stays silent.
// folderReaders names, for Claude Code, the other tools that load its skills
// folder too. They load ~/.claude/skills: a second config folder
// (CLAUDE_CONFIG_DIR, --claude-dir elsewhere) is Claude Code's alone.
func folderReaders(claudeDir, home string) map[string][]string {
	readers := map[string][]string{}
	if home == "" || filepath.Clean(claudeDir) != filepath.Join(home, ".claude") {
		return readers
	}
	for _, p := range platform.All() {
		if p.ReadsClaudeSkills {
			readers[string(platform.ClaudeCode)] = append(readers[string(platform.ClaudeCode)], string(p.ID))
		}
	}
	return readers
}

// unreadHistory says whether a platform's history counts as not read, and
// why: the tool to read it with is missing, the read failed, or part of it
// was lost (a record over the limit, a database too large for one query).
// Sessions in hand do not make it read: a use may be in what was lost.
func unreadHistory(parsed *usage.Stats, err error) (string, bool) {
	switch {
	case errors.Is(err, usage.ErrNoSQLite):
		return "reading its SQLite history needs the sqlite3 CLI, which was not found in PATH", true
	case err != nil:
		return fmt.Sprintf("its SQLite history could not be read: %v", err), true
	case parsed != nil && parsed.IncompleteEvidence:
		return "at least one transcript record exceeded the parser limit or could not be read", true
	}
	return "", false
}

// readFailureIsNews says whether a SQLite read that failed still has to be
// said: one cause, one warning. With no session in hand the block for a
// platform with no evidence says it; when part was read, the warning about
// incomplete evidence did.
func readFailureIsNews(parsed *usage.Stats, err error) bool {
	return err != nil && !errors.Is(err, usage.ErrNoSQLite) && parsed != nil && parsed.Sessions > 0 && !parsed.IncompleteEvidence
}

// heldAsReview is the subject of a warning's "… as REVIEW": the tool's own
// items and, when its history could not be read and it loads Claude Code's
// skills folder too, the skills there: one may be in use here, unseen.
func heldAsReview(p platform.Info, unread bool) string {
	if unread && p.ReadsClaudeSkills {
		return "its items, and the skills of Claude Code's own folder that it loads too, are shown"
	}
	return "its items are shown"
}

// pinnedClockWarning says that SOURCE_DATE_EPOCH pins reap's clock, when the
// pin cannot be right for this stack: a transcript is more than a day newer
// than it, or it lies more than a day ahead of the real clock. A capture made
// with a fixed clock set after its data gets no warning. A shell that exports
// the variable for its own reasons (nix) used to measure every age against a
// date decades back, in silence.
func pinnedClockWarning(pinned, real, newest time.Time, path string) (scan.Warning, bool) {
	const slack = 24 * time.Hour
	why := ""
	switch {
	case pinned.IsZero():
		return scan.Warning{}, false
	case newest.After(pinned.Add(slack)):
		why = "a transcript here is newer than that"
	case pinned.After(real.Add(slack)):
		why = "that is in the future"
	default:
		return scan.Warning{}, false
	}
	return scan.Warning{
		Path:     path,
		Msg:      fmt.Sprintf("the clock is pinned to %s by %s, and %s: ages and windows are measured against it. Unset %s to use today's date.", pinned.Format("2006-01-02"), clock.EnvVar, why, clock.EnvVar),
		Advisory: true,
	}, true
}

func retentionWarning(opts options, st *usage.Stats) (scan.Warning, bool) {
	if strings.TrimSpace(opts.claudeDir) == "" || st == nil || !opts.hasClaudeCode {
		return scan.Warning{}, false
	}
	retention, explicit := scan.RetentionDays(opts.claudeDir)
	setting := fmt.Sprintf("cleanupPeriodDays is not set, so Claude Code's default of %d %s applies", retention, report.Plural(retention, "day"))
	if explicit {
		setting = fmt.Sprintf("cleanupPeriodDays is set to %d", retention)
	}

	switch {
	case opts.days > retention:
		return scan.Warning{
			Path: opts.claudeDir,
			Msg: fmt.Sprintf(
				"the requested %d-day window cannot be filled: %s, and transcripts older than that are deleted, so %d %s is the furthest back any verdict here can reach.",
				opts.days, setting, retention, report.Plural(retention, "day")),
			Advisory: true,
		}, true

	case st.CorpusSpanDays() >= int(float64(retention)*corpusReachesHorizon):
		return scan.Warning{
			Path: opts.claudeDir,
			Msg: fmt.Sprintf(
				"the oldest transcript on disk is %d %s old and %s, so the retention sweep is deleting evidence about as fast as it accumulates. Anything used less often than that is invisible here, not merely cold. Raise cleanupPeriodDays in settings.json to keep more history.",
				st.CorpusSpanDays(), report.Plural(st.CorpusSpanDays(), "day"), setting),
			Advisory: true,
		}, true
	}
	return scan.Warning{}, false
}

// observationFrom converts one transcript's parsed stats into the shape the
// durable digest stores: counts by category and name, plus the latest
// timestamp seen in that transcript.
func observationFrom(one *usage.Stats) evidence.Observation {
	o := evidence.Observation{
		Uses:   map[string]map[string]int{},
		Errors: map[string]map[string]int{},
		Last:   map[string]map[string]time.Time{},
	}
	addUse := func(cat, name string, n int, ts time.Time) {
		if n == 0 {
			return
		}
		if o.Uses[cat] == nil {
			o.Uses[cat], o.Last[cat] = map[string]int{}, map[string]time.Time{}
		}
		o.Uses[cat][name] += n
		if ts.After(o.Last[cat][name]) {
			o.Last[cat][name] = ts
		}
		if ts.After(o.At) {
			o.At = ts
		}
	}
	for cat, byName := range one.Uses {
		for name, n := range byName {
			addUse(string(cat), name, n, one.Last[cat][name])
		}
	}
	// A call whose server the name alone cannot settle (a server can be named
	// a__b) is kept under its whole name as well: LookupServer reads it there.
	if one.ToolSep == "" {
		for tool, n := range one.ToolCalls {
			if usage.CreditedServer(tool) == tool {
				continue // filed under this very name already
			}
			addUse(string(scan.CatMCP), tool, n, one.ToolLast[tool])
		}
	}
	// Uses before the window are not use in the window, and are history all the
	// same: this record is what the older verdicts read.
	olderUses, olderLast := one.OlderUses()
	for cat, byName := range olderUses {
		for name, n := range byName {
			addUse(string(cat), name, n, olderLast[cat][name])
		}
	}
	for cat, byName := range one.Errors {
		for name, n := range byName {
			if n == 0 {
				continue
			}
			if o.Errors[string(cat)] == nil {
				o.Errors[string(cat)] = map[string]int{}
			}
			o.Errors[string(cat)][name] += n
		}
	}
	return o
}

func mergeStats(dst, src *usage.Stats) {
	dst.Sessions += src.Sessions
	dst.FilesScanned += src.FilesScanned
	dst.SkippedByCutoff += src.SkippedByCutoff
	// Counts, evidence flags and measured totals merge in usage.MergeInto: they
	// are sums over messages, and a message belongs to exactly one transcript.
	// The corpus bracket is deliberately NOT merged. It is only ever compared
	// against a per-platform setting (cleanupPeriodDays is Claude Code's), and a
	// merged span reads like one platform's while describing all of them — which
	// is the bug this warning shipped with in its first draft: an 81-day corpus
	// belonging to another agent, measured against Claude Code's 30-day horizon.
	// Callers needing a span must take it from the per-platform Stats.
	usage.MergeInto(dst, src)
}
