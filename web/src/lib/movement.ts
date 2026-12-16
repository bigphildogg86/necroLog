type Point = { x: number; y: number }

export function fitCoordinates(points: Point[], width: number, height: number, zoom: number, pan: Point) {
  let minX = points[0].x
  let minY = points[0].y
  let maxX = minX
  let maxY = minY
  for (const { x, y } of points) {
    minX = Math.min(minX, x)
    minY = Math.min(minY, y)
    maxX = Math.max(maxX, x)
    maxY = Math.max(maxY, y)
  }
  const scale = Math.min(Math.max(width - 88, 1) / Math.max(maxX - minX, 64),
    Math.max(height - 88, 1) / Math.max(maxY - minY, 64)) * zoom
  const originX = (minX + maxX) / 2
  const originY = (minY + maxY) / 2
  const centerX = width / 2 + pan.x
  const centerY = height / 2 + pan.y
  return {
    scale,
    project: ({ x, y }: Point) => ({ x: centerX + (x - originX) * scale, y: centerY + (y - originY) * scale }),
    unproject: ({ x, y }: Point) => ({ x: originX + (x - centerX) / scale, y: originY + (y - centerY) / scale }),
  }
}

export function coordinateGridStep(scale: number) {
  const target = 82 / scale
  const power = 10 ** Math.floor(Math.log10(target))
  return power * ([1, 2, 5, 10].find((multiple) => multiple * power >= target) ?? 10)
}
