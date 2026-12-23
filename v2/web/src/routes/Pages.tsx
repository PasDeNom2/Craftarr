import { A } from '@solidjs/router';
import { Icon } from '../ui/Icon';
import type { IconName } from '../ui/icons-data';

function Empty(props: { icon: IconName; title: string; text: string; action?: { href: string; label: string } }) {
  return (
    <section class="panel">
      <div class="empty">
        <Icon name={props.icon} size="lg" />
        <h2 class="display">{props.title}</h2>
        <p>{props.text}</p>
        {props.action && <A class="btn primary" href={props.action.href}><Icon name="plus" size="sm" />{props.action.label}</A>}
      </div>
    </section>
  );
}

export function NotFound() {
  return <Empty icon="alert" title="Page introuvable" text="Cette adresse ne correspond à aucune page." action={{ href: '/', label: 'Retour aux serveurs' }} />;
}
