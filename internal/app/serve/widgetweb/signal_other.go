//go:build !aix && !darwin && !dragonfly && !freebsd && !illumos && !linux && !netbsd && !openbsd && !solaris

package widgetweb

import (
	"context"

	"github.com/term-llm/term-llm/internal/widgets"
)

func InstallStopSignal(context.Context, *widgets.Manager) func() {
	return func() {}
}
