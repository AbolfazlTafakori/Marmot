import { createContext } from 'react';

/**
 * The element in the console's header row that receives a page's main action.
 * The console provides it; without one the action is drawn where it is written.
 */
export const PageActionsContext = createContext<HTMLElement | null>(null);
