import {Cover} from '../parts/Cover';
import {SCENES} from '../parts/timeline';

export const Title = () => (
  <Cover from={SCENES.title.from} logoHeight={300} logoTop={290} drawAt={0} lineAt={22} lineStyle={{top: 690, fontSize: 64, fontWeight: 900}}>
    API も MCP もエージェントも束ねる、MCP ゲートウェイ
  </Cover>
);
