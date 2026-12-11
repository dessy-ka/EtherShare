import React, { useMemo, useState } from 'react';
import type { Transfer } from '../types/ethershare';
import { TransferRow } from '../components/TransferRow';
import { ArrowLeft } from 'lucide-react';

interface AllTransfersProps {
  transfers: Transfer[];
  onBack: () => void;
  onPause: (id: string) => void;
  onResume: (id: string) => void;
  onRetry: (id: string) => void;
  onCancel: (id: string) => void;
}

type FilterKind = 'all' | 'active' | 'completed' | 'failed';
const PER_PAGE = 4;

export const AllTransfers: React.FC<AllTransfersProps> = ({
  transfers,
  onBack,
  onPause,
  onResume,
  onRetry,
  onCancel,
}) => {
  const [filter, setFilter] = useState<FilterKind>('all');
  const [page, setPage] = useState(1);

  const activeCount = useMemo(
    () => transfers.filter((t) => t.state === 'active' || t.state === 'queued' || t.state === 'preparing' || t.state === 'paused').length,
    [transfers]
  );

  const filtered = useMemo(() => {
    return transfers.filter((t) => {
      if (filter === 'all') return true;
      if (filter === 'active')
        return t.state === 'active' || t.state === 'queued' || t.state === 'preparing' || t.state === 'paused';
      if (filter === 'completed') return t.state === 'completed';
      if (filter === 'failed') return t.state === 'failed' || t.state === 'cancelled' || t.state === 'interrupted';
      return true;
    });
  }, [transfers, filter]);

  const totalPages = Math.max(1, Math.ceil(filtered.length / PER_PAGE));
  const safePage = Math.min(page, totalPages);
  const pageItems = filtered.slice((safePage - 1) * PER_PAGE, safePage * PER_PAGE);

  return (
    <div className="fade-in">
      <button type="button" className="back" onClick={onBack}>
        <ArrowLeft size={16} aria-hidden="true" /> Back to Send
      </button>
      <h1 className="pageheading">All Transfers</h1>
      <div className="muted">Monitor your active and previous file transfers.</div>

      <div className="allfilters">
        <button
          type="button"
          className={`filter ${filter === 'all' ? 'active' : ''}`}
          onClick={() => {
            setFilter('all');
            setPage(1);
          }}
        >
          All
        </button>
        <button
          type="button"
          className={`filter ${filter === 'active' ? 'active' : ''}`}
          onClick={() => {
            setFilter('active');
            setPage(1);
          }}
        >
          Active <span className="count">{activeCount}</span>
        </button>
        <button
          type="button"
          className={`filter ${filter === 'completed' ? 'active' : ''}`}
          onClick={() => {
            setFilter('completed');
            setPage(1);
          }}
        >
          Completed
        </button>
        <button
          type="button"
          className={`filter ${filter === 'failed' ? 'active' : ''}`}
          onClick={() => {
            setFilter('failed');
            setPage(1);
          }}
        >
          Failed
        </button>
      </div>

      <div className="panel">
        {pageItems.length === 0 ? (
          <div className="muted">No transfers in this view.</div>
        ) : (
          pageItems.map((t) => (
            <TransferRow
              key={t.id}
              transfer={t}
              onPause={onPause}
              onResume={onResume}
              onRetry={onRetry}
              onCancel={onCancel}
            />
          ))
        )}
      </div>

      {filtered.length > PER_PAGE && (
        <div className="pagination">
          <span>
            Showing {(safePage - 1) * PER_PAGE + 1}–{Math.min(safePage * PER_PAGE, filtered.length)} of{' '}
            {filtered.length} transfers
          </span>
          <div className="pages">
            <button
              type="button"
              className="page-btn"
              disabled={safePage === 1}
              onClick={() => setPage((p) => Math.max(1, p - 1))}
            >
              ‹
            </button>
            {Array.from({ length: totalPages }, (_, i) => i + 1).map((n) => (
              <button
                key={n}
                type="button"
                className={`page-btn ${safePage === n ? 'active' : ''}`}
                onClick={() => setPage(n)}
              >
                {n}
              </button>
            ))}
            <button
              type="button"
              className="page-btn"
              disabled={safePage === totalPages}
              onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
            >
              ›
            </button>
          </div>
        </div>
      )}
    </div>
  );
};
