import { Call, Events } from '@wailsio/runtime';
import type {
  DiagnosticInfo,
  IncomingRequest,
  NetworkStatus,
  PeerEndpoint,
  SelectedFileInfo,
  Transfer,
  TrustedDevice,
} from '../types/ethershare';

const SERVICE = 'ethershare/backend/app.Service';

function call<T>(method: string, ...args: unknown[]): Promise<T> {
  return Call.ByName(`${SERVICE}.${method}`, ...args) as Promise<T>;
}

export const bridge = {
  getNetworkStatus: () => call<NetworkStatus>('GetNetworkStatus'),
  getPeers: () => call<PeerEndpoint[]>('GetPeers'),
  selectFiles: () => call<SelectedFileInfo[]>('SelectFiles'),
  selectFolder: () => call<SelectedFileInfo[]>('SelectFolder'),
  selectReceiveFolder: () => call<string>('SelectReceiveFolder'),
  sendFiles: (peerID: string, paths: string[]) => call<string>('SendFiles', peerID, paths),
  acceptTransfer: (transferID: string) => call<void>('AcceptTransfer', transferID),
  rejectTransfer: (transferID: string) => call<void>('RejectTransfer', transferID),
  getIncomingRequests: () => call<IncomingRequest[]>('GetIncomingRequests'),
  pauseTransfer: (transferID: string) => call<void>('PauseTransfer', transferID),
  resumeTransfer: (transferID: string) => call<void>('ResumeTransfer', transferID),
  retryTransfer: (transferID: string) => call<void>('RetryTransfer', transferID),
  cancelTransfer: (transferID: string) => call<void>('CancelTransfer', transferID),
  getActiveTransfers: () => call<Transfer[]>('GetActiveTransfers'),
  getTransferHistory: () => call<Transfer[]>('GetTransferHistory'),
  clearHistory: () => call<void>('ClearHistory'),
  generatePairingCode: () => call<{ code: string; expires_at: string }>('GeneratePairingCode'),
  startPairing: (peerID: string) => call<{ code: string; expires_at: string }>('StartPairing', peerID),
  cancelPairing: () => call<void>('CancelPairing'),
  declinePairing: (peerID: string) => call<void>('DeclinePairing', peerID),
  initiatePairing: (peerID: string, code: string) =>
    call<{ peer_id: string; peer_name: string; success: boolean }>('InitiatePairing', peerID, code),
  getTrustedDevices: () => call<TrustedDevice[]>('GetTrustedDevices'),
  revokeTrust: (deviceID: string) => call<void>('RevokeTrust', deviceID),
  getSettings: () => call<Record<string, string>>('GetSettings'),
  updateSetting: (key: string, value: string) => call<void>('UpdateSetting', key, value),
  getDiagnostics: () => call<DiagnosticInfo>('GetDiagnostics'),
  openReceiveFolder: () => call<void>('OpenReceiveFolder'),
  on: (eventName: string, cb: (data: unknown) => void) => Events.On(eventName, (ev) => cb(ev.data)),
};
