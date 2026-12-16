import { createContext, useContext } from 'react';
import type { LiveEvent } from '@/shared/hooks/useLiveEvents';

export interface LiveTelemetry {
  events: LiveEvent[];
  connected: boolean;
  rxMbps: number;
  txMbps: number;
  rxHistory: number[];
  rttHistory: number[];
  openWizard: () => void;
}

export const LiveContext = createContext<LiveTelemetry>({
  events: [],
  connected: false,
  rxMbps: 0,
  txMbps: 0,
  rxHistory: [0, 0],
  rttHistory: [0, 0],
  openWizard: () => {},
});

export const useLive = () => useContext(LiveContext);
