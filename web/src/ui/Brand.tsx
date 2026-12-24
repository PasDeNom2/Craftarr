import { A } from '@solidjs/router';
import { Show } from 'solid-js';
import { update } from '../lib/update';

/** Logo : matrice 4×4 dont les points allumés dessinent un « C ». */
const MARK = [1, 1, 1, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1, 1, 1, 0];

export function BrandMark() {
  return (
    <span class="brand-mark" aria-hidden="true">
      <i>{MARK.map((l) => <b class={l ? 'l' : ''} />)}</i>
    </span>
  );
}

export function Brand() {
  return (
    <div class="brand">
      <BrandMark />
      <span class="brand-name">Craftarr</span>
      <Show when={update()?.current}>{(v) => <A class="brand-ver" classList={{ new: update()!.available }} href="/settings#sec-update" title="Mise à jour de Craftarr">{v()}</A>}</Show>
    </div>
  );
}
