import {AbsoluteFill} from 'remotion';
import {FadeIn} from '../parts/FadeIn';
import {Logo} from '../parts/Logo';

export const Outro = () => (
  <AbsoluteFill style={{backgroundColor: '#FFC21A'}}>
    <div style={{position: 'absolute', left: 120, top: 128}}>
      <Logo fontSize={120} />
    </div>
    <FadeIn
      name="Tagline"
      at={14}
      style={{
        left: 116,
        top: 330,
        fontFamily: 'Barlow',
        fontWeight: 800,
        fontSize: 196,
        lineHeight: 0.98,
        letterSpacing: '-0.03em',
      }}
    >
      One interface.
      <br />
      Many connections.
    </FadeIn>
    <FadeIn
      name="Install command"
      at={36}
      style={{
        left: 120,
        top: 788,
        padding: '22px 36px 26px',
        borderRadius: 12,
        background: '#132022',
        color: '#FFC21A',
        fontFamily: 'IBM Plex Mono',
        fontWeight: 500,
        fontSize: 40,
      }}
    >
      docker pull ghcr.io/nonchan7720/manifold
    </FadeIn>
    <FadeIn
      name="Repository"
      at={46}
      style={{left: 120, top: 920, fontFamily: 'Barlow', fontWeight: 700, fontSize: 48}}
    >
      github.com/nonchan7720/manifold
    </FadeIn>
    <FadeIn
      name="License"
      at={46}
      style={{right: 120, top: 920, fontFamily: 'Barlow', fontWeight: 700, fontSize: 48}}
    >
      MIT License
    </FadeIn>
  </AbsoluteFill>
);
