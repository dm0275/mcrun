import { useLayoutEffect, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { getServerLogs, ServerInfo } from './api';
import { CopyButton } from './CopyButton';

function LogLines({ text }: { text: string }) {
  return text.split('\n').map((line, index) => {
    // Minecraft uses both [INFO] and [Server thread/INFO] prefixes.
    const level = line.match(/(?:\[|\/)(INFO|WARN|ERROR|FATAL)\b/)?.[1];
    return <span key={index} data-level={level}>{index > 0 && '\n'}{line}</span>;
  });
}

export function ServerLogs({ server }: { server: ServerInfo }) {
  const [tail, setTail] = useState(200);
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [following, setFollowing] = useState(true);
  const output = useRef<HTMLPreElement>(null);
  const active = server.status !== 'exited' && server.status !== 'stopped';
  const polling = active && autoRefresh && following;
  const logs = useQuery({
    queryKey: ['serverLogs', server.worldName, server.status, tail],
    queryFn: ({ signal }) => getServerLogs(server.worldName, tail, signal),
    refetchInterval: polling ? 5000 : false,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: polling,
    refetchOnReconnect: polling,
    retry: false,
    gcTime: 0,
  });

  const text = logs.data?.text;
  useLayoutEffect(() => {
    const view = output.current;
    if (view && following) view.scrollTop = view.scrollHeight;
  }, [text, following]);

  return (
    <section className="server-logs" aria-label="Server logs">
      <div className="logs-header">
        <h3>Server logs</h3>
        {logs.data && <span className="muted">Updated {new Date(logs.dataUpdatedAt).toLocaleTimeString()}</span>}
      </div>
      <div className="logs-controls">
        <select aria-label="Log lines" value={tail} onChange={(event) => {
          setTail(Number(event.target.value));
          setFollowing(true);
        }}>
          {[50, 100, 200, 500, 1000].map((n) => <option key={n} value={n}>Last {n} lines</option>)}
        </select>
        <label className="checkbox-row">
          <input type="checkbox" checked={active && autoRefresh} disabled={!active}
            onChange={(event) => setAutoRefresh(event.target.checked)} />
          Auto-refresh (5s)
        </label>
        <button type="button" aria-label="Refresh logs" disabled={logs.isFetching}
          onClick={() => logs.refetch()}>
          <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true">
            <path d="M21 4v6h-6M21 10a9 9 0 1 0-2 8" />
          </svg>
          Refresh
        </button>
        <CopyButton text={output} label="Copy logs" caption="Copy logs" disabled={!text} />
      </div>
      {logs.error && <p role="alert" className="error">{logs.error.message}</p>}
      {logs.isPending && <p role="status" className="muted">Loading logs…</p>}
      {logs.data === null && <p className="muted">No container logs available for this world.</p>}
      {text === '' && <p className="muted">This container hasn’t written any logs yet.</p>}
      {logs.data?.truncated && <p className="muted">Output limited to the most recent 512 KiB.</p>}
      {text && (
        <>
          <pre ref={output} className="logs-output" tabIndex={0} aria-label="Log output"
            onScroll={(event) => {
              const view = event.currentTarget;
              setFollowing(view.scrollHeight - view.scrollTop - view.clientHeight <= 4);
            }}><LogLines text={text} /></pre>
          {!following && (
            <div className="logs-footer">
              {active && autoRefresh && <span>Auto-refresh paused while you read.</span>}
              <button type="button" onClick={() => {
                setFollowing(true);
                if (active && autoRefresh) logs.refetch();
              }}>Jump to latest ↓</button>
            </div>
          )}
        </>
      )}
    </section>
  );
}
