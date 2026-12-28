import { useEffect, useId, useRef, type ReactNode } from 'react';
import { useI18n } from '../i18n/useI18n';
import { ErrorMessage } from './index';

/**
 * A modal question before a destructive action. It stays open while the action
 * runs and shows why it was refused. Focus starts on Cancel.
 */
export function ConfirmDialog({
  title,
  confirmLabel,
  busy,
  error,
  onConfirm,
  onCancel,
  children,
}: {
  title: string;
  confirmLabel: string;
  busy: boolean;
  error: unknown;
  onConfirm: () => void;
  onCancel: () => void;
  children: ReactNode;
}) {
  const { m } = useI18n();
  const titleId = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    const el = dialog.current;
    el?.showModal();
    cancel.current?.focus();
    return () => {
      el?.close();
    };
  }, []);
  // Chrome closes a modal dialog on its own when Escape is pressed repeatedly,
  // whatever onCancel says. Stopping the key press keeps React in charge; the
  // listener is on the document because a disabled button gives up the focus.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      e.preventDefault();
      if (!busy) onCancel();
    };
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [busy, onCancel]);
  return (
    <dialog
      ref={dialog}
      aria-labelledby={titleId}
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) onCancel();
      }}
    >
      <div className="dialogbody">
        <header className="bar">
          <h2 id={titleId}>{title}</h2>
        </header>
        <div className="pad stack">
          <p>{children}</p>
          <ErrorMessage error={error} />
          <div className="actions">
            <button type="button" className="btn primary" disabled={busy} onClick={onConfirm}>
              {confirmLabel}
            </button>
            <button type="button" className="btn" ref={cancel} disabled={busy} onClick={onCancel}>
              {m.common.cancel}
            </button>
          </div>
        </div>
      </div>
    </dialog>
  );
}
