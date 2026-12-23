import { ICONS, type IconName } from './icons-data';

/** Icône SVG Keyline. size : sm (16), xs (14), lg (22) ; par défaut 18 px. */
export function Icon(props: { name: IconName; size?: 'xs' | 'sm' | 'lg'; class?: string }) {
  return (
    <svg
      class={`ic${props.size ? ' ' + props.size : ''}${props.class ? ' ' + props.class : ''}`}
      viewBox="0 0 24 24"
      aria-hidden="true"
      innerHTML={ICONS[props.name]}
    />
  );
}
