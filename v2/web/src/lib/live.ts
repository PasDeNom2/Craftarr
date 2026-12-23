/* Connexion temps réel unique (/api/ws), partagée par toute l'interface.
   Abonnements comptés par sujet ; à la reconnexion, chaque abonnement est rejoué avec son point de reprise. */
import { createSignal } from 'solid-js';
import { sessionExpired } from './session';
import { translate } from './serverText';

export type LiveMsg = { t: string; [k: string]: unknown };
type Sub = { count: number; resume?: () => { epoch: number; after: number } };

const subs = new Map<string, Sub>();
const listeners = new Set<(m: LiveMsg) => void>();
let ws: WebSocket | null = null;
let retry = 0;
let timer: number | undefined;
let wanted = false;

const [connected, setConnected] = createSignal(false);
export { connected };

export function onLive(fn: (m: LiveMsg) => void): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

function send(o: object) {
  if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify(o));
}

function sendSub(topic: string, s: Sub) {
  send({ t: 'sub', topic, ...(s.resume ? s.resume() : {}) });
}

/** S'abonne à un sujet ; resume fournit le point de reprise (console). Renvoie la fonction de désabonnement. */
export function subscribe(topic: string, resume?: Sub['resume']): () => void {
  const s = subs.get(topic);
  if (s) s.count++;
  else {
    const n = { count: 1, resume };
    subs.set(topic, n);
    sendSub(topic, n);
  }
  return () => {
    const cur = subs.get(topic);
    if (!cur) return;
    if (--cur.count === 0) {
      subs.delete(topic);
      send({ t: 'unsub', topic });
    }
  };
}

function connect() {
  clearTimeout(timer);
  const sock = new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/api/ws`);
  ws = sock;
  sock.onopen = () => {
    retry = 0;
    setConnected(true);
    subs.forEach((s, topic) => sendSub(topic, s));
  };
  sock.onmessage = (e) => {
    let m: LiveMsg;
    try { m = translate(JSON.parse(e.data as string) as LiveMsg); } catch { return; }
    listeners.forEach((fn) => fn(m));
  };
  sock.onclose = (e) => {
    if (ws !== sock) return;
    ws = null;
    setConnected(false);
    if (e.code === 4001) return sessionExpired();
    if (!wanted) return;
    // reconnexion : 0,5 s, 1 s, 2 s… plafonnée à 15 s, avec un peu d'aléa pour étaler les clients
    const d = Math.min(15000, 500 * 2 ** retry++) * (0.8 + Math.random() * 0.4);
    timer = window.setTimeout(connect, d);
  };
}

export function startLive() {
  if (wanted) return;
  wanted = true;
  connect();
}

export function stopLive() {
  wanted = false;
  clearTimeout(timer);
  ws?.close();
  ws = null;
  setConnected(false);
}
