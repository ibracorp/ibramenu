import { useEffect, useState } from "react";
import { Icon } from "./Brand";
import { Menu } from "./Menu";
import { chooseTheme, chosenTheme, showTheme, type Theme } from "./theme";

const names: [Theme, string][] = [
  ["light", "Light"],
  ["dark", "Dark"],
  ["device", "Match my device"],
];

/** The button that switches between light and dark. Its icon is the current choice. */
export function ThemeSwitch() {
  const [theme, setTheme] = useState(chosenTheme);

  useEffect(() => {
    showTheme(theme);
  }, [theme]);

  // A choice made in another tab of this browser shows here as well.
  useEffect(() => {
    const changed = () => setTheme(chosenTheme());
    window.addEventListener("storage", changed);
    return () => window.removeEventListener("storage", changed);
  }, []);

  return (
    <div className="theme-switch">
      <Menu
        label={<Icon name={theme} />}
        name="Appearance"
        listLabel="Appearance"
        current={names.find(([value]) => value === theme)?.[1]}
        choices={names.map(([value, name]) => [
          name,
          () => {
            chooseTheme(value);
            setTheme(value);
          },
        ])}
      />
    </div>
  );
}
