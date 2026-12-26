import './styles/base.css';
import './styles/chat.css';
import './styles/places.css';
import './styles/extra.css';
import './styles/looks.css';
import './styles/splash.css';
import './styles/ios.css';
import { render } from 'preact';
import './theme';
import './notices';
import './keys';
import { why } from './i18n';
import { fatal, needName, online, ready, start } from './store';
import { Incoming } from './ui/calls';
import { Gate, NeedName } from './ui/gate';
import { Layers } from './ui/kit';
import { Shell, useTitle } from './ui/shell';
import { Splash, curtain } from './ui/splash';

function App() {
  useTitle();
  const inside = online.value && !fatal.value && !needName.value;
  return (
    <>
      {inside ? <Shell /> : (ready.value || fatal.value) && curtain.value !== 'down' && (online.value && !fatal.value ? <NeedName /> : <Gate />)}
      <Incoming />
      <Layers />
      {curtain.value !== 'up' && <Splash />}
    </>
  );
}

render(<App />, document.getElementById('app')!);
start().catch((e) => { console.error(why(e), e); fatal.value = e instanceof Error ? e.message : String(e); });
