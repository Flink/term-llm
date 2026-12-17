package mcpstart

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/term-llm/term-llm/internal/llm/engine"
	"github.com/term-llm/term-llm/internal/mcp"
)

// ConfigLoader is the config-loading dependency shared by preparation and
// startup. Nil uses Manager.LoadConfig. Overrides should load the given manager,
// not replace it, so the immutable run identity and last-good policy are retained.
type ConfigLoader func(*mcp.Manager) error

// PreparedSelection owns the single identity-bound manager used for selection
// validation/repair and startup. Active is safe for this run; Durable retains
// the non-overlay part (or the requested value after an implicit load failure).
// Empty selections without an overlay have no manager and Loaded is false.
// Preparing never starts servers.
type PreparedSelection struct {
	Manager    *mcp.Manager
	Active     string
	Durable    string
	Loaded     bool
	explicit   bool
	strict     bool
	bestEffort []string
}

// PrepareSelection loads once, validates explicit selections before any startup,
// and repairs implicit selections using the same manager that Enable will use.
func PrepareSelection(identity, selection string, explicit bool, warnings io.Writer, load ConfigLoader, opts ...PrepareOptions) (*PreparedSelection, error) {
	var opt PrepareOptions
	for _, o := range opts {
		if o.Overlay != nil {
			opt.Overlay = o.Overlay
		}
		if o.SkipAutoSelect {
			opt.SkipAutoSelect = true
		}
		opt.CarryOverlay = append(opt.CarryOverlay, o.CarryOverlay...)
	}

	prepared := &PreparedSelection{
		Durable:  selection,
		explicit: explicit,
		strict:   opt.Overlay != nil && opt.Overlay.Strict,
	}
	reqNames := ParseServerList(selection)
	var autoNames []string
	if !explicit && opt.Overlay != nil {
		if !opt.SkipAutoSelect {
			autoNames = opt.Overlay.Names()
		} else {
			autoNames = intersectServerNames(opt.CarryOverlay, opt.Overlay.Names())
		}
	}
	if len(reqNames) == 0 && len(autoNames) == 0 && opt.Overlay == nil {
		if explicit {
			prepared.Durable = ""
		}
		return prepared, nil
	}

	prepared.Manager = mcp.NewUnloadedManager(mcp.WithPolicyIdentity(identity))
	if opt.Overlay != nil {
		prepared.Manager.SetConfigOverlay(opt.Overlay)
	}
	if load == nil {
		load = (*mcp.Manager).LoadConfig
	}
	if err := load(prepared.Manager); err != nil {
		hasOverlay := opt.Overlay != nil || prepared.Manager.HasConfigOverlay()
		if prepared.Manager.StrictConfig() {
			prepared.strict = true
		}
		if explicit || hasOverlay {
			return nil, fmt.Errorf("load MCP config: %w", err)
		}
		if warnings != nil {
			fmt.Fprintf(warnings, "warning: failed to load MCP config: %v\n", err)
		}
		return prepared, nil
	}
	prepared.Loaded = true
	if prepared.Manager.StrictConfig() {
		prepared.strict = true
	}

	overlayNames := prepared.Manager.OverlayNames()
	if explicit {
		cleaned, err := CleanSelection(prepared.Manager, selection, true, warnings)
		if err != nil {
			return nil, err
		}
		prepared.Active = cleaned
		prepared.Durable = excludeServerNames(cleaned, overlayNames)
		prepared.keepRequestedWhenStrict(selection, overlayNames)
		return prepared, nil
	}

	overlaySet := toNameSet(overlayNames)
	var implicitNonOverlay []string
	var bestEffortCandidates []string
	for _, name := range reqNames {
		if overlaySet[name] {
			bestEffortCandidates = append(bestEffortCandidates, name)
		} else {
			implicitNonOverlay = append(implicitNonOverlay, name)
		}
	}
	bestEffortCandidates = append(bestEffortCandidates, autoNames...)
	if opt.Overlay == nil && !opt.SkipAutoSelect {
		bestEffortCandidates = append(bestEffortCandidates, overlayNames...)
	}

	cleanedNonOverlay, _ := CleanSelection(prepared.Manager, strings.Join(implicitNonOverlay, ","), false, warnings)
	keptBestEffort := cleanBestEffort(prepared.Manager, bestEffortCandidates, warnings)
	activeNames := NormalizeSelection(append(ParseServerList(cleanedNonOverlay), keptBestEffort...))
	prepared.Active = strings.Join(activeNames, ",")
	prepared.bestEffort = keptBestEffort
	prepared.Durable = cleanedNonOverlay
	prepared.keepRequestedWhenStrict(selection, overlayNames)
	return prepared, nil
}

// keepRequestedWhenStrict records the requested, unrepaired non-overlay
// selection as Durable for --strict-mcp-config runs. Global names are only
// unavailable for this run, so new sessions must store them rather than the
// strict-repaired (usually empty) selection.
func (p *PreparedSelection) keepRequestedWhenStrict(selection string, overlayNames []string) {
	if p.strict {
		p.Durable = excludeServerNames(strings.Join(NormalizeSelection(ParseServerList(selection)), ","), overlayNames)
	}
}

// CanPersist permits successful repair or an explicit override (including an
// intentional empty selection). An implicit load failure or --strict-mcp-config
// run never rewrites stored state.
func (p *PreparedSelection) CanPersist() bool {
	if p.strict {
		return false
	}
	return p.Loaded || p.explicit
}

func (p *PreparedSelection) repairImplicit(warnings io.Writer) {
	bestSet := toNameSet(p.bestEffort)
	var nonBest []string
	for _, name := range ParseServerList(p.Active) {
		if !bestSet[name] {
			nonBest = append(nonBest, name)
		}
	}
	cleanedNonBest, _ := CleanSelection(p.Manager, strings.Join(nonBest, ","), false, warnings)
	keptBest := cleanBestEffort(p.Manager, p.bestEffort, warnings)
	active := NormalizeSelection(append(ParseServerList(cleanedNonBest), keptBest...))
	p.Active = strings.Join(active, ",")
	p.bestEffort = keptBest
	if !p.strict {
		p.Durable = excludeServerNames(cleanedNonBest, p.Manager.OverlayNames())
	}
}

// Enable reuses preparation's manager. Sampling/provider configuration can be
// supplied after provider/engine construction; no connection config is re-read.
// Enable and tool-call policy rechecks still use the manager's metadata cache.
func (p *PreparedSelection) Enable(ctx context.Context, engine *engine.Engine, warnings io.Writer, opts *MCPOptions) (*mcp.Manager, error) {
	if !p.Loaded || p.Active == "" {
		return nil, nil
	}
	if !p.explicit {
		// Refresh policy, not connection config: a restriction added between
		// preparation and startup must still repair an implicit selection.
		if err := p.Manager.RefreshPolicy(); err != nil {
			return nil, err
		}
		p.repairImplicit(warnings)
		if p.Active == "" {
			return nil, nil
		}
	}
	manager, err := enableLoadedServers(ctx, p.Manager, p.Active, p.bestEffort, engine, warnings, opts)
	if err != nil {
		return nil, err
	}
	p.Active = strings.Join(manager.EnabledServers(), ",")
	if !p.strict {
		p.Durable = excludeServerNames(p.Active, manager.OverlayNames())
	}
	return manager, nil
}
