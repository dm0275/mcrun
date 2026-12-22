import React from 'react';
import ReactDOM from 'react-dom/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { AcceptLink } from './AccountLinks';
import Dashboard from './Dashboard';
import './styles.css';

const queryClient = new QueryClient();

// Strip the secret before any network request from the application. Keep
// it out of query keys, storage and browser history.
const prefix = '#account=';
const token = location.hash.startsWith(prefix) ? location.hash.slice(prefix.length) : null;
if (token !== null) history.replaceState(null, '', location.pathname);
window.addEventListener('hashchange', () => {
  if (location.hash.startsWith(prefix)) location.reload();
});

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <QueryClientProvider client={queryClient}>
      {token !== null ? <AcceptLink token={token} /> : <Dashboard />}
    </QueryClientProvider>
  </React.StrictMode>,
);
