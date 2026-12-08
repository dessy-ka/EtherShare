import React from 'react';
import { Check } from 'lucide-react';

interface CompletionModalProps {
  open: boolean;
  message: string;
  onClose: () => void;
}

export const CompletionModal: React.FC<CompletionModalProps> = ({ open, message, onClose }) => {
  if (!open) return null;
  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="completion-modal" onClick={(e) => e.stopPropagation()}>
        <div className="success-mark">
          <Check size={28} strokeWidth={2.2} aria-hidden="true" />
        </div>
        <h2>All transfers completed</h2>
        <p>{message}</p>
        <button type="button" className="primary" onClick={onClose}>
          Done
        </button>
      </div>
    </div>
  );
};
