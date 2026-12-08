import React, { useMemo, useState } from 'react';
import type { Transfer } from '../types/ethershare';
import { TransferRow } from '../components/TransferRow';
import { ArrowLeft } from 'lucide-react';

interface ReceivedFilesProps {
  transfers: Transfer[];
  receiveDir: string;
  onBack: () => void;
  onOpenFolder: () => void;
}

type ReceivedFilter = 'all' | 'active';
const PER_PAGE = 4;

export const ReceivedFiles: React.FC<ReceivedFilesProps> = ({
  transfers,
  receiveDir,
  onBack,
  onOpenFolder,
}) => {
  // v0.7: Received Files has only All and Active filters
  const [filter, setFilter] = useState<ReceivedFilter>('all');
  const [page, setPage] = useState(1);

  const incoming = useMemo(
    () => transfers.filter((t) => t.direction === 'receive'),
    [transfers]
  );

  const activeCount = useMemo(
    () => incoming.filter((t) => t.state === 'active' || t.state === 'queued').length,
    [incoming]
  );

  const filtered = useMemo(() => {
    if (filter === 'active') {
      return incoming.filter((t) => t.state === 'active' || t.state === 'queued');
    }
    return incoming;
  }, [incoming, filter]);

  const totalPages = Math.max(1, Math.ceil(filtered.length / PER_PAGE));
  const safePage = Math.min(page, totalPages);
  const pageItems = filtered.slice((safePage - 1) * PER_PAGE, safePage * PER_PAGE);

  return (
    <div className="fade-in">
      <button type="button" className="back" onClick={onBack}>
        <ArrowLeft size={16} aria-hidden="true" /> Back to Receive
      </button>

      <div className="transferhead">
        <div>
          <h1 className="pageheading">Received Files</h1>
          <div className="muted">
            Monitor files being received and everything saved in {receiveDir || 'Downloads / EtherShare'}.
          </div>
        </div>
        <button type="button" className="secondary" onClick={onOpenFolder}>
          Open folder
        </button>
      </div>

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
      </div>

      <div className="panel">
        {pageItems.length === 0 ? (
          <div className="muted">No received files in this view.</div>
        ) : (
          pageItems.map((t) => <TransferRow key={t.id} transfer={t} showActions={false} />)
        )}
      </div>

      {filtered.length > PER_PAGE && (
        <div className="pagination">
          <span>
            Showing {(safePage - 1) * PER_PAGE + 1}–{Math.min(safePage * PER_PAGE, filtered.length)} of{' '}
            {filtered.length} files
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
