import { useEffect, useRef, useState, type FormEvent } from 'react'
import { mapBounds, type MapBounds } from '@/lib/movement'
import shared from '@/styles/shared.module.css'
import styles from '@/pages/MovementPage.module.css'

export type MapBackground = { bitmap: ImageBitmap; bounds: MapBounds; filename: string }

const formats = new Set(['image/png', 'image/jpeg', 'image/webp'])
const fields = ['Left X', 'Top Y', 'Right X', 'Bottom Y']

export default function MapBackgroundControls({ background, onChange }: {
  background: MapBackground | null; onChange: (value: MapBackground | null) => void
}) {
  const [file, setFile] = useState<File>()
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string>()
  const generation = useRef(0)

  useEffect(() => () => { generation.current++ }, [])

  async function apply(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const bounds = mapBounds([
      String(form.get('Left X') ?? ''), String(form.get('Top Y') ?? ''),
      String(form.get('Right X') ?? ''), String(form.get('Bottom Y') ?? ''),
    ])
    if (!bounds) {
      setError('Enter valid game tile coordinates for corners at least one tile apart.')
      return
    }
    if (!file || !formats.has(file.type) || file.size > 20 * 1024 * 1024) {
      setError('Choose a PNG, JPEG, or WebP image up to 20 MiB.')
      return
    }
    setLoading(true)
    setError(undefined)
    const attempt = ++generation.current
    try {
      const bitmap = await createImageBitmap(file)
      if (generation.current !== attempt) {
        bitmap.close()
        return
      }
      if (bitmap.width * bitmap.height > 32_000_000) {
        bitmap.close()
        setError('Choose a map crop under 32 megapixels.')
        return
      }
      onChange({ bitmap, bounds, filename: file.name })
    } catch {
      if (generation.current === attempt) setError('This image could not be opened.')
    } finally {
      if (generation.current === attempt) setLoading(false)
    }
  }

  return <details className={styles.backgroundPanel}>
    <summary>Map background{background && <span> · {background.filename}</span>}</summary>
    <p id="map-background-help">Choose a top-down map crop. Enter the game tile coordinates of the image’s upper-left and lower-right edges. The image stays in this tab.</p>
    <form className={styles.filters} onSubmit={apply}>
      <label>Map image
        <input type="file" accept="image/png,image/jpeg,image/webp" aria-describedby="map-background-help"
          onChange={(event) => setFile(event.target.files?.[0])} />
      </label>
      {fields.map((label) => <label key={label}>{label}
        <input type="number" name={label} step="any" required />
      </label>)}
      <button type="submit" disabled={loading || !file}>{loading ? 'Opening…' : 'Apply background'}</button>
      {background && <button type="button" disabled={loading} onClick={() => { setError(undefined); onChange(null) }}>Remove background</button>}
    </form>
    {error && <p className={shared.error} role="alert">{error}</p>}
  </details>
}
