import { fireEvent, render, screen, within } from '@testing-library/preact';
import { expect, it, vi } from 'vitest';
import { MCP } from './MCPModal';
import { AppStore } from '../../stores/app-store';
import { StoreContext } from '../../app/context';
import { normalizeMCPState } from '../../stores/store-utils';

function testStore(): AppStore {
  return new AppStore({
    prefix: '',
    version: 'test',
    sidebarCategories: [],
    agentName: '',
    agentNames: [],
    title: '',
    locationSharing: false,
    worktrees: false,
    hub: null,
    vapidKey: '',
  });
}

it('marks proxy servers and withholds removal for runtime-only servers', () => {
  const store = testStore();
  store.mcp.value = {
    ...store.mcp.value,
    ...normalizeMCPState({
      servers: [
        { name: 'bridge-docs', status: 'ready', tools: 2, proxy: true },
        { name: 'local', status: 'ready', tools: 1 },
      ],
      enabled: [],
    }),
  };
  store.toggleMCP = vi.fn(async () => {});
  store.removeMCPServer = vi.fn(async () => true);
  render(
    <StoreContext.Provider value={store}>
      <MCP />
    </StoreContext.Provider>,
  );

  const proxyRow = screen.getByText('bridge-docs').closest('.mcp-row') as HTMLElement;
  expect(within(proxyRow).getByText('proxy')).toHaveAttribute(
    'title',
    'Provided by the credential proxy (Bridge)',
  );
  expect(screen.queryByRole('button', { name: 'More actions for bridge-docs' })).toBeNull();

  const localRow = screen.getByText('local').closest('.mcp-row') as HTMLElement;
  expect(within(localRow).queryByText('proxy')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'More actions for local' }));
  expect(screen.getByRole('menuitem', { name: 'Remove server' })).toBeVisible();
});

it.each([false, true])(
  'keeps linked removal limited to device-managed installations (manager %s)',
  (manager) => {
    const store = testStore();
    store.linkedDevicesMode.value = true;
    store.linkedMCPManage.value = manager;
    store.mcp.value = {
      ...store.mcp.value,
      ...normalizeMCPState({
        servers: [
          { name: 'shared', can_remove: false },
          { name: 'installed', can_remove: true },
        ],
        enabled: [],
      }),
    };
    store.toggleMCP = vi.fn(async () => {});
    render(
      <StoreContext.Provider value={store}>
        <MCP />
      </StoreContext.Provider>,
    );

    expect(screen.queryByRole('button', { name: 'More actions for shared' })).toBeNull();
    if (!manager) {
      expect(screen.queryByRole('button', { name: 'More actions for installed' })).toBeNull();
      return;
    }
    fireEvent.click(screen.getByRole('button', { name: 'More actions for installed' }));
    expect(screen.getByRole('menuitem', { name: 'Remove server' })).toBeVisible();
  },
);
