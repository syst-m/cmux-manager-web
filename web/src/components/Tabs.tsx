/**
 * Tabs — the underline tab bar. Two flavours: routed (`to`, rendered as
 * NavLink — the machine page's Overview/Logs/Terminal) and local (buttons
 * with aria-selected — the Config page's Env/Files/Secrets).
 */

import { NavLink } from 'react-router-dom';

export interface TabDef {
  id: string;
  label: string;
  to?: string;
}

interface RoutedProps {
  tabs: TabDef[];
}

interface LocalProps {
  tabs: TabDef[];
  active: string;
  onSelect: (id: string) => void;
}

export function Tabs(props: RoutedProps | LocalProps) {
  const { tabs } = props;
  if ('active' in props) {
    const { active, onSelect } = props as LocalProps;
    return (
      <div className="tabs" role="tablist">
        {tabs.map((t) => (
          <button key={t.id} role="tab" aria-selected={t.id === active} onClick={() => onSelect(t.id)}>
            {t.label}
          </button>
        ))}
      </div>
    );
  }
  return (
    <nav className="tabs">
      {tabs.map((t) => (
        <NavLink key={t.id} to={t.to ?? '#'}>
          {t.label}
        </NavLink>
      ))}
    </nav>
  );
}