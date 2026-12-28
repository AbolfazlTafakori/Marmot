import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { useI18n } from '../i18n/useI18n';
import { ErrorMessage } from './index';

/**
 * A modal question before a destructive action. It stays open while the action
 * runs and shows why it was refused. Focus starts on Cancel and goes back to
 * the control that opened it, or to the page title if that control is gone.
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
  // Set at once on confirming; `busy` arrives only with the next render.
  const running = useRef(false);
  // Read while rendering, before the dialog takes the focus.
  const [opener] = useState(() => document.activeElement);
  useEffect(() => {
    const el = dialog.current;
    el?.showModal();
    cancel.current?.focus();
    return () => {
      el?.close();
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
      else document.querySelector<HTMLElement>('h1[tabindex]')?.focus();
    };
  }, [opener]);
  // Disabled buttons cannot hold the focus, so the dialog holds it meanwhile.
  useEffect(() => {
    running.current = busy;
    if (busy) dialog.current?.focus();
    else if (error) cancel.current?.focus();
  }, [busy, error]);
  // Chrome closes a modal dialog on its own when Escape is pressed repeatedly,
  // whatever onCancel says. Stopping the key press keeps React in charge; the
  // listener is on the document because a disabled button gives up the focus.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      e.preventDefault();
      if (!running.current) onCancel();
    };
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [onCancel]);
  return (
    <dialog
      ref={dialog}
      tabIndex={-1}
      aria-labelledby={titleId}
      onCancel={(e) => {
        e.preventDefault();
        if (!running.current) onCancel();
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
            <button type="button" className="btn" ref={cancel} disabled={busy} onClick={onCancel}>
              {m.common.cancel}
            </button>
            <button
              type="button"
              className="btn danger"
              disabled={busy}
              onClick={() => {
                running.current = true;
                onConfirm();
              }}
            >
              {confirmLabel}
            </button>
          </div>
        </div>
      </div>
    </dialog>
  );
}
