import type { ReactNode } from "react";
import "./river-empty.css";

type Scene = "call" | "summit" | "crossing" | "lookout" | "drift";

export function RiverEmpty({scene, title, children}: {scene: Scene; title: string; children?: ReactNode}) {
  const src = import.meta.env.BASE_URL + "river/" + scene;
  return <div className="river-empty" data-scene={scene}>
    <div className="river-content">
      <img className="river-day" src={src + "-light.svg"} alt=""/>
      <img className="river-night" src={src + "-dark.svg"} alt=""/>
      <h3>{title}</h3>
      {children}
    </div>
  </div>;
}
